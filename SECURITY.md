# Security

A live screen system for the services of one church. Anyone can follow the current slide without an account, and
nothing about them is stored. Only two accounts can change what is shown.

## Safeguards

- Passwords are hashed with Argon2id, and failed logins are limited.
- The session cookie is `HttpOnly`, `Secure` and `SameSite=Strict`. Changing a password ends the sessions of its
  account.
- Every change needs authentication, and requests from other sites are refused.
- Requests, connections and logs have size limits.
- The containers run without root, read-only and with no capabilities, and are not exposed directly to the internet.
- Every change to the code is checked for known vulnerabilities and for secrets, and dependencies are updated weekly.

## Reporting a vulnerability

Please report security problems privately to the repository owner, through the contact on their GitHub profile, rather
than in a public issue. Say what you found, how to reproduce it and what it allows. Reports are answered on a
best-effort basis.
