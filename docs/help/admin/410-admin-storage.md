---
id: admin-storage
group: Privacy and security
title: Storage
---

**Admin → Storage** shows where the Lounge keeps its data, media and backups, what kind of disk each folder is on, how full it is, and whether the Lounge can write to it. Use it to plan space and to check a network share mounted for media or backups.

## What it shows

For each folder (data, media, backups):
- **Where** it is on the server.
- **What kind of disk**: local, SMB/CIFS, NFS, and so on.
- **How full** the disk is.
- Whether the Lounge **can write** to it, or that it's **missing** (not made yet).

## The data folder or MySQL

Accounts, conversations, bots and settings are kept either in the **data folder** (the default, `-data-dir`) or in a **MySQL** database.

**The data folder** keeps everything in memory and writes each change to a log on disk (`journal.jsonl`), folding it into `snapshot.json` when the log passes 32 MB. It suits one server with up to a few dozen people.
- **Every change is on disk before it's reported done.** When several changes arrive together (many people sending at once), one write to disk covers them all, so a slower disk holds things up less.
- **Read positions** (how far each person has read) are saved in a batch every few seconds, and when the Lounge stops normally (`docker compose down`, `docker stop`, Ctrl+C). If the server crashes or loses power, the last few seconds of read positions may be lost, and those messages show as unread again; nothing else is. Deleting a conversation or an account, or someone turning off **Show when I'm online and what I've read**, removes their read positions at once, including any not yet saved.
- **Memory use** grows with the number of messages, and starting up reads everything back. With many people or several years of history, move to MySQL.
- Keep it on a **local disk** (see below), and give the container time to stop cleanly rather than killing it.

**MySQL** suits larger servers and keeps memory use low; read positions are batched the same way.

**Message search** looks through the newest 50,000 messages in scope with the data folder, and the newest 5,000 with MySQL. Each person can run two searches at a time, and the server runs at least four at once (one per processor core on bigger machines); more wait their turn. That keeps one person, or a script on someone's API token, from slowing everyone else down.

## Putting media and backups on a NAS (Docker)

Media and backups can live on a network share the **host** mounts; keep accounts and chats (the data folder) on a **local disk**, because network file systems don't lock files reliably.

1. Mount the share on the host, owned by the Lounge's user (uid `10001`). Keep the share's password in a root-only credentials file, not in `.env` or `/etc/fstab` itself.
   - **SMB**: in `/etc/fstab`, with `vers=3.0,seal` (encrypted), `uid=10001,gid=10001,file_mode=0600,dir_mode=0700`.
   - **NFS**: `vers=3,hard`; on the NAS, files owned by uid `10001`. NFSv3 isn't encrypted, so keep it on your own network.
2. Create `media` and `backups` folders on it, and `sudo mount -a`.
3. In `.env`, set `LOUNGE_MEDIA_PATH` and `LOUNGE_BACKUP_PATH` to those folders.
4. Start with the storage overlay: `docker compose -f docker-compose.yml -f docker-compose.storage.yml --profile auto up -d`.
5. Open **Admin → Storage** and check both folders show the network disk and are writable.

`docker-compose.storage.yml` has the full instructions and examples.

For **file servers people browse** (not the Lounge's own storage), use **Network shares** instead. [[admin-netshares|Network shares]] For **copies of backups elsewhere**, use off-site copies. [[admin-backups|Backups]]

## Privacy and security

- Media and backups contain everything people share. Use encrypted transport (SMB 3 with `seal`) and restrict the share to the Lounge's account.
- In the data folder (and in MySQL), saved keys and passwords are encrypted, but messages aren't, apart from end-to-end encrypted conversations. Keep the data folder on an encrypted local disk, readable only by the Lounge's account.
- Backups on a NAS in the same building don't protect against fire or theft: add off-site copies.
