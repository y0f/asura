# Security Policy

## Supported Versions

Only the latest release gets security fixes. `main` is not a stable release.
Upgrade before you report, in case the problem is already fixed.

## Reporting a Vulnerability

**Do not open a public issue or pull request.** Use the
[private report form](https://github.com/y0f/asura/security/advisories/new),
or mail [hi@hu.ci](mailto:hi@hu.ci) if you have no GitHub account.

Please include:

- What an attacker can do, and what access they need for it
- The Asura version, how it is installed, and the database
- The smallest steps that reproduce it
- Logs or screenshots, with secrets and personal data removed
- A suggested fix, if you have one

## What to Expect

We aim to respond within 48 hours. Then we:

1. Reproduce the problem and tell you whether we accept it. If not, we say why.
2. Prepare the fix in private and agree on a disclosure date with you.
3. Release the fix, name it in the release notes, and publish an advisory when
   people who run Asura need to act.
4. Credit you, unless you prefer not.

Please keep the details private until the fix is released.

## Scope

In scope: the server, the agent, `install.sh`, the container image, and the
release files.

Usually not a vulnerability:

- Something that a super admin, or someone with access to the server or its
  configuration, may do anyway
- A missing header or hardening setting without a way to abuse it
- A flaw in a dependency that Asura does not reach
- Flooding a server with traffic
- Social engineering

## Testing

Test only on an installation of your own. We take no legal action over research
in good faith that follows this policy.
