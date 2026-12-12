---
id: admin-lockout
group: People and access
title: Locked out: resetting from the server
---

If **no admin can sign in** (a forgotten password, a lost authenticator, single sign-on broken), reset a password from the server's machine. The command talks to the database directly, so the server can keep running.

## Resetting an admin's password

1. Sign in to the machine (or container) that runs the Lounge.
2. List usernames if you need to:
   `./bin/mcp-server reset-password -memory-dsn "$DSN" -list`
3. Reset one:
   `./bin/mcp-server reset-password -memory-dsn "$DSN" ann`
   It prints a **new random password once** and **signs that account out everywhere**.
4. Sign in with it, then choose your own under **Your profile → Change password**.

In Docker, run it inside the Lounge's container (`docker compose exec lounge …`), where the database settings are already set.

## Options

- `-password-stdin`: reads the new password from standard input, so it stays out of your shell history.
- `-turn-off-two-step`: also turns off two-step sign-in, if you can't get a code.
- `-list`: shows the usernames.

## Still "too many attempts"?

Sign-in is paused for a while after repeated failures. Wait **15 minutes**, or restart the server.

## Privacy and security

- Anyone who can run this already holds the database password, so **keep the connection details (`$DSN`, `.env`) as private as the database**.
- After regaining access, find out why you were locked out. If you didn't change anything, check **Activity** for attacks, and change the passwords of other admins.
