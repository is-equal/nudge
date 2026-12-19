# Default secret-file patterns

The setup skill offers this list to block AI agents from reading or editing secret files in a
project. The list is a starting point: the person removes what does not fit and adds the files of
their own stack.

Setup writes the chosen list to the project's `nudge.yaml` (`secret_files`), which filesystem-mcp
applies to its tools in every agent tool, and to each tool's own setting. Blocking is defense in
depth, not full protection. Claude Code applies `Read` and `Edit` deny rules to its own file tools
and, best effort, to shell commands it can parse, such as `cat` [C2], but not to MCP tools. The
real barriers are the sandbox and keeping secrets out of the agent's reach.

Each row is tied to a source in "Sources". "Unverified" marks a point that no source confirmed.
Globs use gitignore syntax: a pattern without `/` matches at any depth. Claude Code accepts a `!`
pattern after a deny pattern to carve out an exception [C2]. Its sandbox reads them otherwise, so
the deny rules take the forms in [tools.md](tools.md), Claude Code, "Secret files".

## Project patterns

### Environment files

| Pattern | What it is | Allow-list exceptions | Source |
|---|---|---|---|
| `.env` | dotenv file with real values | none | [G-Node], [C1], [D] |
| `.env.*` | variants: `.env.local`, `.env.production` | `.env.example` [G-Node]; `.env.sample`, `.env.template` (convention, unverified) | [G-Node], [C1] |
| `*.env` | env files named by purpose, e.g. `prod.env` | `sample.env` (Claude Code example) | [G-VS], [C2] |
| `.envrc` | direnv file; direnv names "Load secrets for deployment" as a use case | none | [DIRENV] |
| `secrets/**` | a folder of secret files | none | [C1] |

### Keys and certificates

| Pattern | What it is | Allow-list exceptions | Source |
|---|---|---|---|
| `*.pem` | PEM data; may hold a private key or only a public certificate | public certs the person names | [G-OpenSSL], [SSH], [AND] |
| `*.key` | private key file (e.g. `config/master.key`, `storage/*.key`) | none | [G-Rails], [G-Laravel] |
| `*.p12`, `*.pfx` | PKCS #12 bundle with private keys | none | [GL], [FL-CS] |
| `*.ppk` | PuTTY private key | none | [G-PuTTY] |
| `secring.*` | "The legacy secret keyring" of GnuPG before 2.1 | none | [GPG] |
| `id_rsa`, `id_ecdsa`, `id_ed25519`, `id_*_sk`, `id_mldsa*` | OpenSSH private keys (the `.pub` files are public) | `*.pub` | [SSH], [GH-SSH] |

Not in the default list: `*.crt`, `*.csr`, `*.der`, `*.cer`. They hold public data; the OpenSSL
template ignores them, but they are not secrets [G-OpenSSL], [AND].

### Cloud and cluster credentials

| Pattern | What it is | Allow-list exceptions | Source |
|---|---|---|---|
| `credentials.json` | service or OAuth credential file (Claude Code example: `config/credentials.json`) | none | [C1] |
| `kubeconfig*` | copied kubeconfig with cluster credentials, e.g. `.idea/kubernetes/configs/kubeconfig_*` | none | [K8S], [G-JetBrains] |
| `*.publishsettings` | Azure App Service publish profile; holds a `userPWD` password for Basic authentication | none | [MS-PS] |

Service account key files have no fixed name; add the path the project uses [GCP].

### Package and registry credentials

| Pattern | What it is | Allow-list exceptions | Source |
|---|---|---|---|
| `.npmrc` | npm config; may hold `_authToken` or `_auth` | none (no token in it: remove the rule) | [NPM] |
| `.pypirc` | PyPI upload config, password in plain text | none | [PYPI], [G-Python] |
| `auth.json` | Composer credentials; keep it in `.gitignore` "to avoid leaking credentials" | none | [COMPOSER] |
| `.git-credentials` | git credential store, plain text | none | [GIT] |
| `.netrc`, `_netrc` | login and password per host | none | [CURL] |
| `nuget.config` | may hold a `ClearTextPassword` | none | [GL] |

### Infrastructure state

| Pattern | What it is | Allow-list exceptions | Source |
|---|---|---|---|
| `*.tfvars`, `*.tfvars.json` | Terraform variables, "likely to contain sensitive data" | `*.tfvars.example` (convention, unverified) | [G-TF] |
| `*.pkrvars.hcl` | Packer variables, "likely to contain sensitive data" | none | [G-Packer] |
| `*.tfstate`, `*.tfstate.*` | Terraform state, "a plaintext file, which includes any secret values" | none | [TF-STATE] |
| `*tfplan*` | saved plan; "treat any saved plan files as potentially-sensitive artifacts" | none | [TF-PLAN] |
| `.terraformrc`, `terraform.rc` | Terraform CLI config; holds "API tokens in CLI configuration files in credentials blocks" | none | [TF-CLI] |

`*tfplan*` matches only the name of the template's example. Add the plan file name that the
project passes to `terraform plan -out` [G-TF].

### Mobile signing

| Pattern | What it is | Allow-list exceptions | Source |
|---|---|---|---|
| `*.jks`, `*.keystore` | Java keystore with the signing key | `debug.keystore` if the person wants (insecure by design) | [G-Android], [AND] |
| `keystore.properties` | signing passwords; Android docs say to keep it secure, out of source control | none | [AND] |
| `key.properties` | Flutter signing passwords; "Keep the key.properties file private" | none | [FLUTTER] |
| `*.p8` | App Store Connect API private key (`AuthKey_*.p8`) | none | [FL-API] |

`*.p12` (above) covers iOS certificate private keys. `.cer` and `.mobileprovision` can be
downloaded again from Apple and are not secrets [FL-CS].

### Other

| Pattern | What it is | Allow-list exceptions | Source |
|---|---|---|---|
| `config/*.secret.exs` | Elixir secret config | none | [G-Elixir] |
| `config/secrets.yml`, `config/initializers/secret_token.rb` | Rails secrets (older Rails) | none | [G-Rails] |
| `.streamlit/secrets.toml` | Streamlit secrets | none | [G-Python] |
| `http-client.private.env.json` | JetBrains HTTP client private values | none | [G-JetBrains] |

### Listed by a template, with no source that calls them secret

The github/gitignore templates ignore these files but give no secret reason. No cited source
says that they hold a secret. Add one when the project's own docs say that it holds one.

| Pattern | Template | What the template says |
|---|---|---|
| `local.properties` | [G-Android] | "Local configuration file (sdk path, etc)" |

Android docs list only tool paths in `local.properties` and reserve it for the Android Gradle
plugin [AND-BUILD].

Not in the default list: `google-services.json`, although [G-Android] ignores it. Firebase says
that "The content of the Firebase config file or object is considered public" [FB].

## Home-directory credential paths

These files live outside the project. A project-level setting does not manage them; mention them
to the person, who can block them in user settings (`~/` paths) or in the sandbox [C2].

- `~/.ssh/id_*` (private keys) [SSH]
- `~/.aws/credentials`, `~/.aws/config`, `~/.aws/sso/cache/`, `~/.aws/cli/cache/` [AWS]
- `~/.config/gcloud/` (ADC: `application_default_credentials.json`; Windows `%APPDATA%\gcloud\`) [GCP]
- `~/.azure/` (Azure CLI config dir; its `config` can hold a storage account key, SAS token and connection string) [AZ]
- `~/.kube/config` [K8S]
- `~/.docker/config.json` (base64 credentials without a credential store) [DOCKER]
- `~/.npmrc`, `~/.pypirc`, `~/.netrc`, `~/.git-credentials`, `~/.config/git/credentials` [NPM], [PYPI], [CURL], [GIT]
- `~/.m2/settings.xml`, `~/.m2/settings-security.xml` [MVN]
- `~/.gradle/gradle.properties` (user-level properties; can hold `systemProp.gradle.wrapperPassword`) [GRADLE]
- `~/.android/debug.keystore` (debug only) [AND]

## Sources

All checked on 2026-12-17.

- [C1] Claude Code settings reference, `permissions.deny`: https://code.claude.com/docs/en/settings-reference
- [C2] Claude Code permissions (Read/Edit rules, `!` carve-outs, `~/` paths, Bash limits): https://code.claude.com/docs/en/permissions
- [G-Node], [G-Python]: `Node.gitignore`, `Python.gitignore` in https://github.com/github/gitignore
- [G-VS] https://github.com/github/gitignore/blob/main/VisualStudio.gitignore
- [G-Rails], [G-Laravel], [G-Elixir]: `Rails.gitignore`, `Laravel.gitignore`, `Elixir.gitignore`
  in https://github.com/github/gitignore
- [G-TF] https://github.com/github/gitignore/blob/main/Terraform.gitignore
- [G-Packer] https://github.com/github/gitignore/blob/main/Packer.gitignore
- [G-Android] https://github.com/github/gitignore/blob/main/Android.gitignore
- [G-OpenSSL] https://github.com/github/gitignore/blob/main/community/OpenSSL.gitignore
- [G-PuTTY], [G-JetBrains]: `PuTTY.gitignore`, `JetBrains.gitignore` in
  https://github.com/github/gitignore/tree/main/Global
- [GL] gitleaks default rules (`pkcs12-file`, `nuget-config-password`): https://github.com/gitleaks/gitleaks/blob/master/config/gitleaks.toml
- [D] dotenv README, "Should I commit my .env file? No.": https://github.com/motdotla/dotenv
- [SSH] ssh-keygen(1), FILES: https://github.com/openssh/openssh-portable/blob/master/ssh-keygen.1
- [GH-SSH] https://docs.github.com/en/authentication/connecting-to-github-with-ssh/generating-a-new-ssh-key-and-adding-it-to-the-ssh-agent
- [AWS] https://docs.aws.amazon.com/cli/latest/userguide/cli-configure-files.html
- [GCP] https://docs.cloud.google.com/docs/authentication/application-default-credentials
- [AZ] https://learn.microsoft.com/en-us/cli/azure/azure-cli-configuration
- [K8S] https://kubernetes.io/docs/concepts/configuration/organize-cluster-access-kubeconfig/
- [DOCKER] https://docs.docker.com/reference/cli/docker/login/
- [NPM] https://docs.npmjs.com/cli/configuring-npm/npmrc
- [PYPI] https://packaging.python.org/en/latest/specifications/pypirc/
- [GIT] https://git-scm.com/docs/git-credential-store
- [CURL] https://curl.se/docs/manpage.html#--netrc
- [MVN] https://maven.apache.org/guides/mini/guide-encryption.html
- [GRADLE] https://docs.gradle.org/current/userguide/build_environment.html
- [AND] https://developer.android.com/studio/publish/app-signing
- [FL-CS] https://docs.fastlane.tools/codesigning/getting-started/
- [FL-API] https://docs.fastlane.tools/app-store-connect-api/
- [DIRENV] https://direnv.net/
- [GPG] https://www.gnupg.org/documentation/manuals/gnupg/GPG-Configuration.html
- [MS-PS] https://learn.microsoft.com/en-us/visualstudio/deployment/tutorial-import-publish-settings-azure
- [COMPOSER] https://getcomposer.org/doc/articles/authentication-for-private-packages.md
- [TF-STATE] https://developer.hashicorp.com/terraform/language/state/sensitive-data
- [TF-PLAN] https://developer.hashicorp.com/terraform/cli/commands/plan
- [TF-CLI] https://developer.hashicorp.com/terraform/cli/config/config-file
- [FLUTTER] https://docs.flutter.dev/deployment/android
- [AND-BUILD] https://developer.android.com/build
- [FB] https://firebase.google.com/docs/projects/learn-more
- Not used: OWASP Secrets Management Cheat Sheet names no file patterns
  (https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html);
  GitGuardian's sensitive-filename list is not public (docs page blocked, unverified).
