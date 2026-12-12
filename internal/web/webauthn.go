package web

// The parts of WebAuthn (https://www.w3.org/TR/webauthn-3/) a passkey
// sign-in needs, with only the standard library: a small CBOR reader, the
// authenticator data, COSE public keys and signature checks.
//
// Attestation (a statement from the device maker about the device) isn't
// asked for ("none"): any passkey the person's browser makes is accepted, as
// most sites do. What matters, and is checked every time: the challenge is
// ours and fresh, the page asking was the Lounge's own (origin and RP id),
// the person was there and unlocked the device (UP and UV flags), and the
// signature is by the key that was registered.

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
)

// COSE algorithms we accept, in the order offered to browsers.
const (
	coseES256 = -7
	coseEdDSA = -8
	coseRS256 = -257
)

var b64u = base64.RawURLEncoding

// decodeB64u accepts base64url with or without padding.
func decodeB64u(s string) ([]byte, error) {
	for len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	return b64u.DecodeString(s)
}

// ---------------------------------------------------------------- CBOR

var errCBOR = errors.New("malformed CBOR")

type cborReader struct {
	b     []byte
	depth int
}

func (r *cborReader) head() (major byte, arg uint64, err error) {
	if len(r.b) == 0 {
		return 0, 0, errCBOR
	}
	ib := r.b[0]
	r.b = r.b[1:]
	major, info := ib>>5, ib&0x1f
	switch {
	case info < 24:
		return major, uint64(info), nil
	case info <= 27:
		n := 1 << (info - 24)
		if len(r.b) < n {
			return 0, 0, errCBOR
		}
		var v uint64
		for _, c := range r.b[:n] {
			v = v<<8 | uint64(c)
		}
		r.b = r.b[n:]
		return major, v, nil
	}
	return 0, 0, errCBOR // indefinite lengths aren't used by authenticators
}

// item reads one value: int64, []byte, string, []any, map[any]any, bool or nil.
func (r *cborReader) item() (any, error) {
	if r.depth++; r.depth > 16 {
		return nil, errCBOR
	}
	defer func() { r.depth-- }()
	major, arg, err := r.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > math.MaxInt64 {
			return nil, errCBOR
		}
		return int64(arg), nil
	case 1:
		if arg > math.MaxInt64 {
			return nil, errCBOR
		}
		return -1 - int64(arg), nil
	case 2, 3:
		if arg > uint64(len(r.b)) {
			return nil, errCBOR
		}
		v := r.b[:arg]
		r.b = r.b[arg:]
		if major == 3 {
			return string(v), nil
		}
		return append([]byte(nil), v...), nil
	case 4:
		if arg > uint64(len(r.b)) {
			return nil, errCBOR
		}
		out := make([]any, 0, arg)
		for i := uint64(0); i < arg; i++ {
			v, err := r.item()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 5:
		if arg > uint64(len(r.b)) {
			return nil, errCBOR
		}
		out := make(map[any]any, arg)
		for i := uint64(0); i < arg; i++ {
			k, err := r.item()
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case int64, string:
			default:
				return nil, errCBOR
			}
			v, err := r.item()
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	case 6: // a tag: the value inside is what counts
		return r.item()
	case 7:
		switch arg {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		}
		return nil, nil // floats and other simple values: not used here
	}
	return nil, errCBOR
}

// cborDecode reads one value and returns what follows it.
func cborDecode(b []byte) (any, []byte, error) {
	r := &cborReader{b: b}
	v, err := r.item()
	return v, r.b, err
}

// ---------------------------------------------------------------- authenticator data

const (
	flagUP = 0x01 // user present
	flagUV = 0x04 // user verified (PIN, fingerprint, face)
	flagBE = 0x08 // can be backed up (a synced passkey)
	flagBS = 0x10 // is backed up
	flagAT = 0x40 // attested credential data follows
)

type authData struct {
	raw       []byte
	rpIDHash  []byte
	flags     byte
	signCount uint32
	aaguid    []byte
	credID    []byte
	coseKey   []byte
}

func parseAuthData(b []byte) (authData, error) {
	if len(b) < 37 {
		return authData{}, errors.New("authenticator data is too short")
	}
	a := authData{raw: b, rpIDHash: b[:32], flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	if a.flags&flagAT != 0 {
		rest := b[37:]
		if len(rest) < 18 {
			return authData{}, errors.New("credential data is too short")
		}
		a.aaguid = rest[:16]
		n := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if n == 0 || n > 1023 || len(rest) < n {
			return authData{}, errors.New("bad credential id")
		}
		a.credID = rest[:n]
		rest = rest[n:]
		_, after, err := cborDecode(rest)
		if err != nil {
			return authData{}, fmt.Errorf("public key: %w", err)
		}
		a.coseKey = rest[:len(rest)-len(after)]
	}
	return a, nil
}

// ---------------------------------------------------------------- COSE keys

func intOf(v any) (int64, bool) { n, ok := v.(int64); return n, ok }

// parseCOSEKey turns a COSE key into a Go public key and its algorithm.
func parseCOSEKey(b []byte) (crypto.PublicKey, int, error) {
	v, rest, err := cborDecode(b)
	if err != nil || len(rest) != 0 {
		return nil, 0, errors.New("malformed public key")
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, 0, errors.New("malformed public key")
	}
	kty, _ := intOf(m[int64(1)])
	alg, _ := intOf(m[int64(3)])
	switch {
	case kty == 2 && alg == coseES256: // EC2, P-256
		crv, _ := intOf(m[int64(-1)])
		x, _ := m[int64(-2)].([]byte)
		y, _ := m[int64(-3)].([]byte)
		if crv != 1 || len(x) != 32 || len(y) != 32 {
			return nil, 0, errors.New("unsupported EC key")
		}
		pt := append(append([]byte{4}, x...), y...)
		if _, err := ecdh.P256().NewPublicKey(pt); err != nil { // on the curve
			return nil, 0, errors.New("invalid EC key")
		}
		return &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}, coseES256, nil
	case kty == 1 && alg == coseEdDSA: // OKP, Ed25519
		crv, _ := intOf(m[int64(-1)])
		x, _ := m[int64(-2)].([]byte)
		if crv != 6 || len(x) != ed25519.PublicKeySize {
			return nil, 0, errors.New("unsupported OKP key")
		}
		return ed25519.PublicKey(x), coseEdDSA, nil
	case kty == 3 && alg == coseRS256:
		n, _ := m[int64(-1)].([]byte)
		e, _ := m[int64(-2)].([]byte)
		if len(n) < 256 || len(n) > 1024 || len(e) == 0 || len(e) > 4 {
			return nil, 0, errors.New("unsupported RSA key (2048 bits or more needed)")
		}
		var ev int
		for _, c := range e {
			ev = ev<<8 | int(c)
		}
		if ev < 3 || ev%2 == 0 {
			return nil, 0, errors.New("invalid RSA key")
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: ev}, coseRS256, nil
	}
	return nil, 0, fmt.Errorf("unsupported key type %d / algorithm %d", kty, alg)
}

func verifySignature(pub crypto.PublicKey, alg int, data, sig []byte) bool {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		h := sha256.Sum256(data)
		return alg == coseES256 && ecdsa.VerifyASN1(k, h[:], sig)
	case ed25519.PublicKey:
		return alg == coseEdDSA && ed25519.Verify(k, data, sig)
	case *rsa.PublicKey:
		h := sha256.Sum256(data)
		return alg == coseRS256 && rsa.VerifyPKCS1v15(k, crypto.SHA256, h[:], sig) == nil
	}
	return false
}

// ---------------------------------------------------------------- client data

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
	TopOrigin   string `json:"topOrigin"`
}

// checkClientData checks what the browser says it signed for.
func checkClientData(raw []byte, typ, challenge, origin string) error {
	var c clientData
	if err := json.Unmarshal(raw, &c); err != nil {
		return errors.New("malformed client data")
	}
	if c.Type != typ {
		return errors.New("wrong ceremony type")
	}
	if subtle.ConstantTimeCompare([]byte(c.Challenge), []byte(challenge)) != 1 {
		return errors.New("wrong challenge")
	}
	if c.Origin != origin {
		return fmt.Errorf("made on %q, not %q", c.Origin, origin)
	}
	if c.CrossOrigin || c.TopOrigin != "" && c.TopOrigin != origin {
		return errors.New("made inside another site's frame")
	}
	return nil
}

// checkFlags: for our RP, with the person there and verified.
func checkAuthData(a authData, rpID string) error {
	want := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(a.rpIDHash, want[:]) != 1 {
		return errors.New("made for another site")
	}
	if a.flags&flagUP == 0 {
		return errors.New("nobody touched the device")
	}
	if a.flags&flagUV == 0 {
		return errors.New("the device didn't check it's you (PIN, fingerprint or face)")
	}
	return nil
}

// ---------------------------------------------------------------- ceremonies

// newPasskey is a checked registration.
type newPasskey struct {
	credID     []byte
	coseKey    []byte
	alg        int
	signCount  uint32
	aaguid     string
	synced     bool
	transports []string
}

// verifyRegistration checks navigator.credentials.create()'s answer.
func verifyRegistration(clientDataJSON, attestationObject []byte, challenge, origin, rpID string) (newPasskey, error) {
	if err := checkClientData(clientDataJSON, "webauthn.create", challenge, origin); err != nil {
		return newPasskey{}, err
	}
	v, _, err := cborDecode(attestationObject)
	if err != nil {
		return newPasskey{}, errors.New("malformed attestation")
	}
	m, _ := v.(map[any]any)
	raw, _ := m["authData"].([]byte)
	a, err := parseAuthData(raw)
	if err != nil {
		return newPasskey{}, err
	}
	if err := checkAuthData(a, rpID); err != nil {
		return newPasskey{}, err
	}
	if a.flags&flagAT == 0 || len(a.credID) == 0 {
		return newPasskey{}, errors.New("no credential in the answer")
	}
	_, alg, err := parseCOSEKey(a.coseKey)
	if err != nil {
		return newPasskey{}, err
	}
	return newPasskey{credID: a.credID, coseKey: a.coseKey, alg: alg, signCount: a.signCount,
		aaguid: hex.EncodeToString(a.aaguid), synced: a.flags&flagBS != 0}, nil
}

// verifyAssertion checks navigator.credentials.get()'s answer against a
// stored key. It returns the authenticator data for the sign count.
func verifyAssertion(clientDataJSON, authenticatorData, signature, coseKey []byte, challenge, origin, rpID string) (authData, error) {
	if err := checkClientData(clientDataJSON, "webauthn.get", challenge, origin); err != nil {
		return authData{}, err
	}
	a, err := parseAuthData(authenticatorData)
	if err != nil {
		return authData{}, err
	}
	if err := checkAuthData(a, rpID); err != nil {
		return authData{}, err
	}
	pub, alg, err := parseCOSEKey(coseKey)
	if err != nil {
		return authData{}, err
	}
	h := sha256.Sum256(clientDataJSON)
	if !verifySignature(pub, alg, append(append([]byte(nil), authenticatorData...), h[:]...), signature) {
		return authData{}, errors.New("the signature doesn't match")
	}
	return a, nil
}
