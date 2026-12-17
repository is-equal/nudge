# Security values of a project

The kit rules `security.md` and `dependencies.md` state outcomes. Where the official sources
disagree or give no number, the kit does not choose: the project records its own value. This
file lists those open points, so the setup skill can ask them in plain words.

All sources were read on 2026-12-17.

## How to ask

1. Ask only if the person opts in, and only the points that fit the project. For example, skip
   the password points when the project has no sign-in.
2. Give each point in four parts: what it is, the options, what each option changes with its
   source, and a suggestion. Use plain words, because the person may know nothing about the topic.
3. Fit the suggestion to the project: its size, its users, its data and the tools it has.
4. Record each answer where the project keeps its decisions (see "Where to record").
5. If the project already records a value, show it and ask only whether it still holds.

## Find what the project already has

Read the files only; run nothing. Say which outcome each tool already covers, and suggest a tool
only for an outcome that nothing covers.

| Look for | Example files | Outcome it covers |
|---|---|---|
| An update bot | `.github/dependabot.yml`, `renovate.json`, `.renovaterc*`, `.github/renovate.json` | update proposals; a cooldown if it is set (Dependabot `cooldown`, Renovate `minimumReleaseAge`) |
| Lock files | `package-lock.json`, `go.sum`, `gradle.lockfile`, `uv.lock`, `Cargo.lock` | the inventory of exact versions |
| A vulnerability audit | a script or a CI step with `npm audit`, `govulncheck`, `osv-scanner`, `pip-audit`, `cargo audit`, `trivy`, `grype` | detection of known vulnerabilities |
| A secret scan | `gitleaks`, `trufflehog` or `detect-secrets` in a hook or CI; GitHub push protection | secrets kept out of commits |
| Static analysis | CodeQL, Semgrep or a linter with security rules in CI | common code flaws |
| An SBOM step | `syft`, `cdxgen`, `npm sbom`, a CycloneDX or SPDX plugin, a build attestation | the SBOM |
| A licence check | a licence plugin, `dependency-review-action` with a licence list | the licence policy |

## The open points

| Point | What it is | Options and what each changes | Suggestion |
|---|---|---|---|
| Security level | How strict the code checks are. OWASP ASVS has three levels. | Level 1: the minimum, about 20% of the requirements. Level 2: "most applications should be striving" for it. Level 3: the highest, for example online banking. Each level adds controls and work (ASVS 5.0, "What is the ASVS"). | Level 2 for an app with accounts and personal data; level 1 for an early, small app. |
| New dependency approval | Who says yes before a new library enters. | The owner approves each one: slower, fewer surprises. Any reviewer approves it in the normal review: faster. No source sets this. | Owner approval for a small team, because each library adds attack surface and upkeep. |
| Update policy | When to move to a new version of a library. | Stay current after a cooldown, typically about 3 days: small, frequent changes, and the wait avoids most malicious releases; outdated dependencies make a security update hard (OpenSSF Developing guide). Update only when there is a need: fewer changes and less churn (OWASP Top 10 A03:2025). | Stay current with a 3-day cooldown if the project has automated tests; a security fix skips the cooldown. |
| Fix deadline | How many days to fix a known vulnerability in a dependency, by severity. | ASVS 15.1.1 asks for documented, risk-based time frames and gives no number. ISO/IEC 18974 (4.3.2) and NIST SSDF (RV.1.3, RV.2.2) ask for a remediation process, with no deadline. A shorter deadline is safer and makes more urgent work. | Critical 7 days, high 30, medium 90. Say that this is common practice, not a standard. |
| Tokens in logs | Whether a log line can hold a hash or a mask of a session token. | Never: the stricter choice, with no trace of a token in logs. A hash or a mask: helps to trace one session; ASVS 5.0 16.2.5 allows it. The OWASP Secrets Management Cheat Sheet forbids a secret in plain text and asks for masking or encryption. | Never, unless the team must trace sessions in logs. |
| Allowed licences | Which licences a dependency can have. | Permissive only (MIT, Apache-2.0, BSD): no duty to publish code. Copyleft (GPL, AGPL) can oblige the project to publish its own code. ISO/IEC 5230 asks for a written licence compliance policy; it does not choose the licences. | Permissive licences plus MPL-2.0 for a closed or hosted app; ask the owner for a new case. |
| SBOM | A list of every component and version, made for each release. | None yet: the lock files are the inventory. One per release: helps users and audits; ASVS 5.0 15.1.2 asks at level 2 for an inventory, such as an SBOM; NIST SSDF PS.3.2 asks for provenance data, such as an SBOM. Format: SPDX or CycloneDX (OpenSSF Developing guide). | One per release once the project ships to users; the lock files until then. |
| Change review | Who reviews a change before it is merged. | A second person or agent reviews each change: catches errors before merge (OpenSSF: review before accepting changes; SLSA Source level 4: two-party review). An independent reviewer that does not see the author's reasoning: finds more, and costs one more review. Neither source treats AI-written code apart. | An independent review for each big change. |
| Password minimum | The shortest password that sign-up accepts. Ask only if the project has passwords. | 8 characters: the ASVS floor. 15 characters: strongly recommended by ASVS 5.0 6.2.1. | 15, with a check against common passwords. |
| Session timeout | When an idle session ends. Ask only if the project has sessions. | A short timeout, such as minutes: less time for a stolen session, and people sign in more often. A long timeout, such as days: fewer sign-ins, and a stolen session lasts longer. ASVS 5.0 7.3.1 asks for a value by risk and gives none. | Fit it to the data: short for an admin panel, longer for a phone app. |

## Where to record

1. Find where the project keeps its decisions. Examples: a decisions section of a security doc, a
   decisions page, or the Conventions section of the instruction file.
2. If the project has none, suggest a decisions section in a security page of its docs folder.
   Write it in the language of its docs, with one row per value: the value, the reason and the
   source.
3. Write only after the person's OK, and show the diff first.

## Sources

- OWASP ASVS 5.0: https://github.com/OWASP/ASVS/tree/master/5.0/en
- OWASP Top 10:2025, A03: https://github.com/OWASP/Top10/blob/master/2025/docs/en/A03_2025-Software_Supply_Chain_Failures.md
- OpenSSF Concise Guide for Developing More Secure Software: https://best.openssf.org/Concise-Guide-for-Developing-More-Secure-Software
- OWASP Secrets Management Cheat Sheet: https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html
- NIST SP 800-218 (SSDF): https://csrc.nist.gov/pubs/sp/800/218/final
- ISO/IEC 5230:2020, Information technology - OpenChain Specification: https://github.com/OpenChain-Project/License-Compliance-Specification
- ISO/IEC 18974:2023, OpenChain security assurance specification: https://github.com/OpenChain-Project/Security-Assurance-Specification
- Dependabot `cooldown`: https://docs.github.com/en/code-security/dependabot/working-with-dependabot/dependabot-options-reference
- Renovate `minimumReleaseAge`: https://github.com/renovatebot/renovate/blob/main/docs/usage/configuration-options.md
