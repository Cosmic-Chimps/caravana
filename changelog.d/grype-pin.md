### Security
- **A newer image scanner.** The image scanner add-on now runs Grype 0.122.1 (it was 0.117.0). Its own fixable high or
  critical vulnerabilities go from 30 to none: the Go standard library, `golang.org/x/net`, `golang.org/x/crypto`, gRPC,
  containerd, go-jose, `klauspost/compress` and `andybalholm/brotli` it was built with all have fixes in it. This matters
  because the scanner pulls private images with your registry credentials. It runs on amd64 and arm64.

### Upgrade
- Nothing to do: the next scan uses the new scanner, and it keeps the vulnerability database already downloaded (the
  database format is the same). The Security page names the scanner 0.122.1 once a scan has run with it.
- The first scans with the new scanner may add or drop a few findings, since Grype matches packages a little
  differently between versions: a few "needs you" items, and their notifications, may open or resolve once without any
  image changing.
