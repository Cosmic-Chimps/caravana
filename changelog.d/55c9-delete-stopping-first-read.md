### Fixed
- **Delete says Caravana is stopping, also at its very first step.** A delete that Caravana's stop caught before
  it had read the app answered a server error (500); it now answers 503 `stopping` with a `Retry-After`, as a
  delete caught waiting for the app does. Nothing was deleted.
