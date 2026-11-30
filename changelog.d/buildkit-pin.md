### Security
- **A newer builder for builds from Git.** Builds run BuildKit 0.35.1 (it was 0.26.2), the rootless image, on amd64 and
  arm64. Of the 203 fixable high or critical vulnerabilities the earlier image had (among them the Go standard
  library it was built with, OpenSSL, PCRE2 and zlib), 3 remain, which BuildKit has no fixed release for yet. This matters because a build clones with the app's
  deploy key or token and pushes with the registry's credentials.

### Upgrade
- Nothing to do: the next build pulls and uses the new builder, and it reuses the app's existing build cache. A
  builder you set yourself with `CARAVANA_BUILDER_IMAGE` stays as it is.
- A build log may now show the warning "failed check for fsverity support" when it reads the cache. It is harmless:
  the new BuildKit checks whether the host's file system supports fsverity, and carries on without it.
