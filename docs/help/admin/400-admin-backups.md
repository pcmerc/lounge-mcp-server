---
id: admin-backups
group: Privacy and security
title: Backups, off-site copies and restoring
---

Backups protect against mistakes, failed disks and attacks. The Lounge makes them itself, can send **encrypted copies off-site** to S3-compatible storage, and restores with one command.

{{shot:admin-backups|Admin → Backups, with off-site copies.}}

## Where data is kept

- Without MySQL, everything is in the data folder (`-data-dir`, default `lounge-data`). With `-memory-dsn` it's in MySQL. `-memory-store` keeps it in memory only (lost at restart; for trying things out).
- Pictures, videos and documents are in the media folder (`-media-dir`).
- **Admin → Storage** shows where each folder is and how full its disk is. [[admin-storage|Storage]]

## Backups on this server

**Admin → Backups** lists the backups in `-backup-dir` (default `backups`, or `LOUNGE_BACKUP_PATH` with Docker).

- One is made **every day** by default (`-backup-every`, `0` = only when you ask), keeping the newest **3** (`-backup-keep`).
- **Make a backup now** makes one.
- **Download** saves one to your computer (asks for your password if you haven't typed it lately).
- **Delete** removes one.

**What's in a backup:** accounts, bots, conversations (with polls, pins and reactions), settings (saved passwords stay encrypted), schedules, memory, and the media folder (pictures, videos, uploads, documents, bots' libraries). Encrypted chats only as ciphertext.

**The secret key** (`lounge-secret-key`) isn't in backups unless the server runs with `-backup-include-key`. **Keep a copy of that file somewhere safe**, apart from the backups: without it, saved API keys and passwords must be entered again.

## Off-site copies (S3)

A backup on the same server doesn't survive a fire, a theft or ransomware. After each backup, an **encrypted copy** can go to an S3-compatible bucket: AWS, Backblaze B2, Wasabi, Cloudflare R2, MinIO.

**Setting it up:**
1. At your storage provider, create a **bucket** and turn on **versioning** or **Object Lock**, so a stolen key can't erase the copies.
2. Create a key **for this bucket only**, allowed to list, read and write (and delete, if the Lounge should remove old copies).
3. In **Admin → Backups → Off-site copies (S3)**, enter the endpoint, region, **Bucket**, **Folder in the bucket**, and the key.
4. Choose a **Backup passphrase** (at least 12 characters) and type it again. **Copies are encrypted with it before they leave this server**: the storage provider can't read them.
5. **Copies to keep there**: how many; `0` never deletes any (with Object Lock, let the bucket's rules remove old ones).
6. Test, then save (asks for your password).
7. **Send off-site** sends the newest backup now.

**Keep the passphrase somewhere safe, away from this server.** Without it, the copies can't be opened by anyone, including you.

**Bringing a copy back:** under **Copies there**, choose one, enter the **Passphrase they were made with**, and press **Bring back**: it's decrypted into this server's backup folder, ready to restore.

## Restoring

1. **Stop the server.**
2. Run `mcp-server -restore lounge-….tar.gz` with the same `-data-dir` or `-memory-dsn`, `-media-dir` and secret key as the server. Add `-restore-replace` to restore over data that's already there (**it's lost**).
   - An encrypted off-site copy (`.tar.gz.enc`) restores directly: the passphrase comes from `LOUNGE_BACKUP_PASSPHRASE`, or is asked for.
   - `mcp-server -decrypt-backup` decrypts one to a plain backup.
3. Start the server as usual.

A backup restores into either the data folder or MySQL, so it also **moves** a Lounge from one to the other.

## Test your backups

Every few months, restore a backup on a spare machine (or with `-test-copy`) and check you can sign in and see conversations. A backup you've never restored isn't a backup yet.

## Privacy and security

- Backups contain **everything**: treat downloaded backups and the backup folder as confidential.
- Auto-delete and retention don't reach existing backups; deleted messages remain until those backups are replaced.
- Keep the **secret key**, the **database password** and the **backup passphrase** in a password manager or safe, apart from the server.
