### Fixed
- **A Team-only password shown by a deploy that Nomad didn't answer in time now stays when that deploy fails.** Such
  a deploy shows the domain's new password at once; if Nomad still had no new version 2 minutes later, the deploy
  failed and the password was deleted, so the one you had copied no longer worked and the next deploy showed another.
  Now the password stays: the next deploy uses it and shows nothing new.
