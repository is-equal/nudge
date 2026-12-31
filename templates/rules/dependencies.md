---
trigger: always_on
description: How to add, update and remove third-party dependencies - the checks before adding, the update cooldown, fix deadlines, licences, the SBOM and approval.
---

# Dependency rules

These rules cover third-party code: libraries, build plugins, CI actions, base images, agent
skills and plugins. Apply them when you add, update or remove one, in any manifest, lock file or
CI file. Secure code and the agent's own process are in `security.md`.

## Project values

The sources ask for a policy but give no number, so the project records its own values. Read
them where the project keeps its security decisions, for example a "Decisions" section of its
security doc or its instruction file.

| Value | What the sources say |
|---|---|
| Approval of a new dependency | no source sets who approves |
| Update policy and cooldown | OpenSSF: stay current after a cooldown, typically about 3 days; Top 10 A03:2025: upgrade only when there is a need |
| Fix deadline per severity | ASVS 15.1.1: documented, risk-based time frames; NIST SSDF RV.2.2: risk-based responses; neither gives a number |
| Allowed licences | OpenSSF: a clear licence; ISO/IEC 5230: a written licence compliance policy |
| SBOM: when and in which format | ASVS 15.1.2 (level 2): an inventory, such as an SBOM; NIST SSDF PS.3.2: provenance data, such as an SBOM; OpenSSF: SPDX or CycloneDX |

If the task needs a value that is missing, ask the owner with the options and their sources, and
record the answer there. If a request breaks one of these rules, follow "When to decide and when
to ask" of the instruction file.

## Before you add a dependency

These checks follow the OpenSSF Evaluating guide and NIST SSDF PW.4.1.

1. Check whether existing code or the standard library covers the need, because each dependency
   adds attack surface and upkeep.
2. Check that it is the genuine project, not a lookalike name or fork.
3. Check that it is maintained: a recent release, more than one maintainer, a security contact and
   no unfixed serious vulnerability.
4. Check its licence against the project's licence policy.
5. Prefer the option with fewer transitive dependencies, and read its install scripts.
6. If the project asks for approval, give the owner what it does, its licence, its maintainers and
   the option without it.

## Versions and updates

1. Use a package manager and commit its lock file, because the lock file is the inventory.
2. Pin CI actions and base images to a hash (Scorecard Pinned-Dependencies). Scorecard also accepts
   the tag of an immutable GitHub Action release.
3. Update after the project's cooldown, because a new release can be malicious. A fix of a known
   vulnerability skips the cooldown.
4. Fix a known vulnerability within the project's deadline for its severity (NIST SSDF PW.4.4,
   RV.2.2).
5. If no fixed version exists, apply a workaround, record it and track the fix (NIST SSDF RV.2.2).
6. Remove a dependency that nothing uses (Top 10 A03:2025).
7. Do not commit a binary that the build can make (Scorecard Binary-Artifacts).
8. Treat a third-party agent skill or plugin as a dependency: review it and pin it. Never pipe a
   downloaded script into a shell (AI Agent Security Cheat Sheet).
9. Keep the inventory that the project's SBOM decision asks for (ASVS 15.1.2, NIST SSDF PS.3.2).

Reach these outcomes with what the project already has: an update bot, an audit script or a scan
in CI. Suggest a new tool only for an outcome that nothing covers, and ask first.

## References

- OpenSSF Concise Guide for Evaluating Open Source Software: https://best.openssf.org/Concise-Guide-for-Evaluating-Open-Source-Software
- OpenSSF Concise Guide for Developing More Secure Software: https://best.openssf.org/Concise-Guide-for-Developing-More-Secure-Software
- NIST SP 800-218, Secure Software Development Framework (SSDF) Version 1.1: https://csrc.nist.gov/pubs/sp/800/218/final
- OWASP ASVS 5.0, chapter V15: https://github.com/OWASP/ASVS/blob/master/5.0/en/0x24-V15-Secure-Coding-and-Architecture.md
- OWASP Top 10:2025, A03: https://github.com/OWASP/Top10/blob/master/2025/docs/en/A03_2025-Software_Supply_Chain_Failures.md
- OWASP Vulnerable Dependency Management Cheat Sheet: https://cheatsheetseries.owasp.org/cheatsheets/Vulnerable_Dependency_Management_Cheat_Sheet.html
- OWASP SCVS: https://github.com/OWASP/Software-Component-Verification-Standard
- OpenSSF Scorecard checks: https://github.com/ossf/scorecard/blob/main/docs/checks.md
- SLSA 1.2: https://github.com/slsa-framework/slsa/tree/v1.2/docs/spec/v1.2
- ISO/IEC 5230:2020, Information technology - OpenChain Specification: https://github.com/OpenChain-Project/License-Compliance-Specification
- ISO/IEC 18974:2023, OpenChain security assurance specification: https://github.com/OpenChain-Project/Security-Assurance-Specification
- ISO/IEC 5962:2021, Information technology - SPDX Specification V2.2.1: https://github.com/spdx/spdx-spec
