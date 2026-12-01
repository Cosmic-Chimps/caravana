### Changed
- **A kept Compose file's app says where secrets live.** Its Variables & secrets page names the form **Add or change a secret**,
  each plain variable links to the file on Source ("change in the file"), and the lede counts one row per service and name. Source
  lists the secrets kept outside the file, and a file that puts a secret's name in its `environment:` is refused at the file, in
  words that name the variable and its service.
