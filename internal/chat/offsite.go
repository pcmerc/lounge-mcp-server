package chat

// Off-site backups: where copies of each backup go (an S3-compatible
// bucket), encrypted with a passphrase before they leave the server. The
// copying itself is in web/offsite.go; this keeps the settings, with the
// secret and the passphrase sealed with the server's key.

import (
	"context"
	"encoding/json"
	"strings"

	"mcpserver/internal/backup/enc"
	"mcpserver/internal/netshare"
	"mcpserver/internal/s3"
)

const offsiteKey = "backups.offsite"

// Offsite is where off-site copies go.
type Offsite struct {
	On            bool   `json:"on"`
	Endpoint      string `json:"endpoint"` // https://s3.eu-central-1.amazonaws.com
	Region        string `json:"region,omitempty"`
	Bucket        string `json:"bucket"`
	Prefix        string `json:"prefix,omitempty"` // a folder in the bucket, e.g. lounge/
	PathStyle     bool   `json:"path_style,omitempty"`
	AccessKey     string `json:"access_key"`
	Secret        string `json:"secret,omitempty"`     // sealed; never sent to the page
	Passphrase    string `json:"passphrase,omitempty"` // sealed; never sent to the page
	Keep          int    `json:"keep"`                 // copies kept there (0: never delete; leave it to the bucket's rules)
	HasSecret     bool   `json:"has_secret,omitempty"`
	HasPassphrase bool   `json:"has_passphrase,omitempty"`
}

func (s *Service) offsite() Offsite {
	var o Offsite
	_ = json.Unmarshal([]byte(s.settingValues()[offsiteKey]), &o)
	o.Secret = s.sealer.openOrEmpty(o.Secret)
	o.Passphrase = s.sealer.openOrEmpty(o.Passphrase)
	return o
}

// OffsiteSettings: for the admin page (no secret, no passphrase).
func (s *Service) OffsiteSettings() Offsite {
	o := s.offsite()
	o.HasSecret, o.HasPassphrase = o.Secret != "", o.Passphrase != ""
	o.Secret, o.Passphrase = "", ""
	return o
}

// OffsiteFull: the settings with the secret and passphrase, for copying.
func (s *Service) OffsiteFull() Offsite { return s.offsite() }

// checkOffsite cleans the settings; blank secrets keep the saved ones when
// the bucket and key are the same.
func (s *Service) checkOffsite(o *Offsite) error {
	old := s.offsite()
	u, err := netshare.CheckEndpoint(o.Endpoint)
	if err != nil {
		return inputErr("%v", err)
	}
	o.Endpoint = u.String()
	o.Bucket = strings.TrimSpace(o.Bucket)
	if !s3BucketRe.MatchString(o.Bucket) {
		return inputErr("the bucket's name: lowercase letters, numbers, dots and dashes")
	}
	o.Region = strings.TrimSpace(o.Region)
	if o.Region != "" && !regionRe.MatchString(o.Region) {
		return inputErr("a region looks like us-east-1 (or auto)")
	}
	p, err := netshare.Clean(o.Prefix)
	if err != nil {
		return inputErr("the folder in the bucket: %v", err)
	}
	if p != "" {
		p += "/"
	}
	o.Prefix = p
	o.AccessKey = strings.TrimSpace(o.AccessKey)
	if o.AccessKey == "" || len(o.AccessKey) > 128 || len(o.Secret) > 256 {
		return inputErr("the access key and secret are needed")
	}
	same := old.Endpoint == o.Endpoint && old.Bucket == o.Bucket && old.AccessKey == o.AccessKey
	if o.Secret == "" && same {
		o.Secret = old.Secret
	}
	if o.Secret == "" {
		return inputErr("the secret is needed")
	}
	if o.Passphrase == "" {
		o.Passphrase = old.Passphrase
	} else if err := enc.CheckPassphrase(o.Passphrase); err != nil {
		return inputErr("%v", err)
	}
	if o.Passphrase == "" {
		return inputErr("choose a backup passphrase: copies are encrypted with it")
	}
	if o.Keep < 0 || o.Keep > 1000 {
		return inputErr("keep 0 to 1000 copies (0: never delete any)")
	}
	o.HasSecret, o.HasPassphrase = false, false
	return nil
}

// SaveOffsite stores the settings.
func (s *Service) SaveOffsite(ctx context.Context, o Offsite) error {
	if err := s.checkOffsite(&o); err != nil {
		return err
	}
	o.Secret = s.sealer.seal(o.Secret)
	o.Passphrase = s.sealer.seal(o.Passphrase)
	b, _ := json.Marshal(o)
	if err := s.store.SetSetting(ctx, offsiteKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// OffsiteClient: an S3 client for settings (checked; blanks filled from
// the saved ones), and the settings as filled.
func (s *Service) OffsiteClient(o Offsite) (*s3.Client, Offsite, error) {
	if err := s.checkOffsite(&o); err != nil {
		return nil, o, err
	}
	c, err := netshare.S3Client(netshare.Config{Kind: netshare.S3, Endpoint: o.Endpoint, Region: o.Region,
		Share: o.Bucket, PathStyle: o.PathStyle, User: o.AccessKey, Password: o.Secret})
	if err != nil {
		return nil, o, inputErr("%v", err)
	}
	return c, o, nil
}
