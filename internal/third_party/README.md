# Third-party code

Copied here (unchanged except for import paths, removed tests and a generator, keyed fields in one struct literal so go vet passes, and, in nfs/rpc, time limits on connecting and on each reply, a 64 MB cap on a reply and a hook to refuse addresses, and two debug messages given their missing argument; in nfs, "host:port" dials one port directly (no portmapper) and addresses are joined so IPv6 works; in xdr2 and nfs/xdr, lengths longer than the rest of a reply are refused before allocating; in smb2, a malformed packet ends the connection (recovered panic, length checks) instead of crashing the program; each change is marked "Lounge") so the
Lounge builds with no downloads beyond its own module. Each folder keeps its
license.

| Folder | From | Version | License |
|---|---|---|---|
| smb2 | github.com/hirochachacha/go-smb2 | v1.1.0 | BSD-2-Clause |
| ber | github.com/geoffgarside/ber | v1.1.0 | BSD-3-Clause |
| md4 | golang.org/x/crypto/md4 | v0.31.0 | BSD-3-Clause |
| nfs | github.com/vmware/go-nfs-client | 2019-06-05 (d43b927) | BSD-2-Clause |
| xdr2 | github.com/rasky/go-xdr/xdr2 | 2017-01-24 (1a41d1a) | ISC |
| xcrypto (ssh, its ciphers, blowfish, curve25519) | golang.org/x/crypto | v0.31.0 | BSD-3-Clause |
| xsys/cpu | golang.org/x/sys/cpu | v0.24.0 | BSD-3-Clause |
| ximage (webp, tiff, bmp and their decoders) | golang.org/x/image | v0.23.0 | BSD-3-Clause |

x/image (picture decoders for WebP, TIFF and BMP) is used by internal/media.

Used by internal/netshare (network shares over SMB, NFS and SFTP; the SFTP
protocol itself, S3 and WebDAV are the Lounge's own code).
