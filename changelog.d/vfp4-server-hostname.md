### Fixed
- **The page of the server Caravana runs on works when the machine's hostname is longer than the server's name**, as on
  Google Cloud, where a hostname is like `web-1.us-central1-c.c.project.internal`. The page used the hostname, so its
  "SSH and open ports" link said "Server not found", and its banners about SSH logins and open ports, its history of
  clean-ups and problems, and its roles could be missing. The page, the Operator overview and an app's Running tab now
  use the server's name, the one the Servers list shows. The page still opens at the hostname's address.
