# Security Policy

## Supported versions

Hearth was retired on December 28, 2026. No version or branch is
supported, including `main`. There will be no fixes, including security
fixes. See [Retired software](https://frostyard.org/retired/).

## Reporting a vulnerability

Use GitHub private vulnerability reporting:
https://github.com/frostyard/hearth/security

Open the Security tab and click **Report a vulnerability**.

Do not open a public issue with the details of a vulnerability. Do not post
credentials in an issue, a pull request or a discussion.

## What to include

- The affected commit or tag.
- The impact: what an attacker can do.
- The steps to reproduce it.

## What hearth holds

hearth generates code and 1 JSON file from Protobuf definitions; it runs no
network service and holds no credential. A problem in a generated permission
check, in the manifest format or in the options' extension numbers is still a
security report: send it through the private route above.
