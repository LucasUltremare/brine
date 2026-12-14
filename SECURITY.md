# Security

Brine runs AI coding agents with wide permissions inside containers on your computer, so
security reports matter a lot to us.

## Reporting a vulnerability

Please report it privately through GitHub: **Security → Report a vulnerability** on this
repository. Do not open a public issue, pull request or discussion for it.

Useful to include:

- what an attacker can do, and from where (a web page, a paired device, a session's
  container, a repository the user opens, another local user);
- the steps to reproduce it, and the Brine version (`brine version`), operating system and
  container runtime;
- any fix you have in mind.

We aim to answer within 7 days and to agree on a disclosure date with you. Reports are
credited in the release notes unless you prefer otherwise.

## Supported versions

Only the latest release gets security fixes.

## In scope

Examples of what we treat as vulnerabilities:

- code in a session's container reaching the host, another session, the control socket, or
  secrets it was not given;
- a web page, or a device without access, controlling Brine or reading terminals;
- a view-only device changing anything;
- secrets (CLI tokens, GitHub sign-ins, device tokens) appearing in logs, API responses,
  events, push notifications, process arguments or container specs;
- the Brine agent getting past its approval rules.

What an agent does inside its own session with the permissions you gave it is expected
behaviour, not a vulnerability.
