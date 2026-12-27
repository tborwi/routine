# Security

Please report security problems privately: on GitHub, open the repository's **Security** tab and choose
**Report a vulnerability**. Don't open a public issue for them. You'll get an answer as soon as someone can look,
and a fix and a release as soon as one is ready.

Fixes go into the latest release only, so keep your server up to date (see
[upgrades](docs/SELF-HOSTING.md#upgrades)).

## How Routine protects your data

- Passwords are stored as bcrypt hashes; session and watch tokens only as SHA-256 hashes.
- Sessions use an HttpOnly, SameSite cookie (Secure on HTTPS). Changes from other sites are refused, and pages
  are served with a strict Content Security Policy.
- Sign-in, pairing and test buzzes are rate-limited.
- Accounts are never joined by matching email addresses.
- Secrets of notification apps (tokens, passwords) are never sent back to the browser in full.
- `ROUTINE_OUTBOUND_PUBLIC_ONLY=true` stops webhooks and other outgoing notifications from reaching your
  private network, for servers that strangers can sign up to.
