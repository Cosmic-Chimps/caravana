### Fixed
- **The promotion preview refuses what the promotion would refuse.** Opening a promotion's page in the console, or
  calling `POST /v1/apps/{id}/promote/preview`, used to answer as if the promotion would work for a person
  without deploy on the target environment, or for a deploy token that would bring in a secret reference it may not
  use. The preview now answers with the same refusal, on the promote page and as `403 not_allowed`.
