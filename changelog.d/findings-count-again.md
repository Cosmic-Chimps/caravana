### Fixed
- **Every app shows how many critical findings its images have again, and how many an update fixes.**
  Since image updates, an app's tag under its status counted only the findings an update fixes or that
  are known exploited, so an app with many critical findings and no update showed nothing. The tag now
  counts every fixable critical finding (else the high ones), adds "update fixes 120" when a scanned
  update exists, and is marked only when there is something to act on: an update, or a known exploited
  finding. Without either it is a plain count with no mark. The needs-you list still raises only what can
  be acted on.
