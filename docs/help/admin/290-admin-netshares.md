---
id: admin-netshares
group: Media and documents
title: Network shares
---

**Admin → Network shares** connects the Lounge to your organization's storage, with no mount and no restart: **SMB** (Windows file servers, most NAS; SMB 2 and 3), **NFS** (version 3), **S3-compatible** buckets (AWS, MinIO, Backblaze B2, Wasabi, Cloudflare R2), **WebDAV** (Nextcloud, ownCloud, NAS web shares) and **SFTP** (any server with SSH). Up to 20 shares.

They aren't Connected apps: those are each person's own accounts, signed in with OAuth; a share is your organization's storage, reached with one account you set up. To put the Lounge's **own** media and backups on a NAS, see [[admin-storage|Storage]].

{{shot:admin-netshares|Adding a network share.}}

## Adding a share

1. Press **Add a share** and choose the kind.
2. Give it a **Share name** people will see.
3. Enter where it is and how to sign in:
   - **SMB**: server, share, folder, user and password (a domain if needed).
   - **NFS**: server and export path (and port if it's not the usual).
   - **S3**: endpoint (https), region, bucket, an optional folder, access key and secret; **path-style** for MinIO and some others.
   - **WebDAV**: the https address, user and password.
   - **SFTP**: server, port, user; sign in with **the Lounge's own key** (shown in the share's settings: add it to the account's `authorized_keys`) or a password.
4. Press **Test**. For SFTP it shows the server's **key fingerprint**: press **Trust this key** only if it's the one you expect (check it on the server). Any other key is refused from then on.
5. Choose access (below), and save (asks for your password).

## Access

Each share starts **read-only and for admins only**. For each one you choose:

- **People who may browse it and import files**: into a bot's library, My documents, the document lab or a collection: admins only, admins and the people you pick, or everyone signed in.
- **Bots** that may read it: they get the tools `share_list` and `share_read`. **Anyone who can talk to such a bot can ask it about these files**, so choose bots whose audience may see them. Bots on cloud models (or with a cloud backup model) are left out unless you tick **Bots on cloud models too**.
- **Writing**: off by default; then nothing is written, by anyone. On: the bots you chose also get `share_write`, for text files.
- **Largest file read or imported (MB)**: 20 unless you change it, up to 100.

## The log

Every read, write, import and failure is in the share's **Log** (the last 500).

## Privacy and security

- **Use an account made for the Lounge** with only the access it needs, read-only where possible. For NFS, a user and group ID other than root; the export needs the `insecure` option (the Lounge doesn't run as root) and should be limited to this server's address.
- **Paths can't leave the share's folder**; cloud metadata and link-local addresses are refused, and redirects aren't followed.
- Passwords, S3 secrets and the Lounge's SFTP key are **encrypted at rest** and never sent back to the page.
- **Encryption in transit**: SFTP and https are encrypted; SMB 3 is when the server asks for it (turn on encryption on the share); **NFSv3 isn't**, so keep NFS on your own network. S3 and WebDAV need https (http only on your own network).

## Troubleshooting

- **Test fails for SMB.** Check the share name, the user's rights, and that SMB 2 or 3 is enabled.
- **NFS "permission denied".** Add `insecure` to the export and allow this server's address; check the user and group IDs.
- **SFTP "unknown host key".** Press **Test** and **Trust this key** after checking it.
- **S3 "signature doesn't match".** Check the region and the secret; try **path-style**.
