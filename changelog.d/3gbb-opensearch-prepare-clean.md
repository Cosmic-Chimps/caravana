### Fixed
- **An OpenSearch backup or restore no longer fails at its first step on a busy server.** Nomad sometimes reports that a
  command in the container ended before it started, while it in fact runs on with its output lost. The two short steps
  that prepare the snapshot folder were then run again, and when every try was answered that way the run failed with
  "no answer from the container". They now keep a result file, as the other steps do, and Caravana reads there how they
  ended.
