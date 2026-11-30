### Security
- **A newer builder for builds from Git.** Builds run BuildKit 0.35.1 (it was 0.26.2), the rootless image, on amd64 and
  arm64. Of the 203 fixable high or critical vulnerabilities the earlier image had (among them the Go standard
  library it was built with, OpenSSL, PCRE2 and zlib), 3 remain, which BuildKit has no fixed release for yet. This matters because a build clones with the app's
  deploy key or token and pushes with the registry's credentials.

### Upgrade
- Nothing to do: the next build pulls and uses the new builder. A builder you set yourself with
  `CARAVANA_BUILDER_IMAGE` stays as it is.
