package nomadjob

import (
	"strconv"
	"strings"
)

// The linger wrapper: a task that exits at once keeps its output for a moment longer.
//
// Why. Nomad's docker driver loses the output of a container that exits within milliseconds
// (hashicorp/nomad#6931, open). It starts the docklog plugin only after the container has started
// (Nomad 2.0.7, drivers/docker/driver.go:447) and stops it as soon as the container exits (run() in
// drivers/docker/handle.go:282 defers shutdownLogger), and docklog's Stop() cancels its ContainerLogs read before it
// has copied anything (drivers/docker/docklog/docker_logger.go:195). Measured on the lab: a batch task that only
// echoed and exited lost its output 3 times in 24; the same command followed by `sleep 1` or `sleep 2` lost nothing in
// 60. So a task whose output Caravana reads after it ended runs through this wrapper, which keeps the container
// alive lingerSeconds longer, with the command's own exit code.
//
// What removes it. Nomad fixing #6931: then this file, the wrapper in the tasks that use lingerArgs and lingerShell,
// the schedule run's LingerTask and its image (DefaultLingerImage) go.
//
// Like Translate, everything here is pure.

// lingerSeconds is how long a wrapped task stays alive after its command ended.
const lingerSeconds = 2

// lingerScript is the wrapper, a POSIX sh script for `sh -c`. $0 is a name, $1 the "not found" marker path (or empty)
// and the rest the command. The command runs as a child, so the wrapper can forward TERM to it (Nomad's stop),
// wait until it is really gone, sleep and exit with its code. Only TERM is forwarded: a background job of a
// non-interactive shell starts with INT and QUIT ignored, so forwarding them would do nothing.
//
// With a marker path the wrapper checks first that the program exists, looking on PATH like a shell would, and if
// not creates the marker and exits 127: Docker would have refused to start such a container, and Caravana tells
// that from a program that ended with 127 by the marker (schedule runs, ScheduleRunState). It then runs the file it
// found, not the bare name, so a name the shell also has as a builtin (echo, printf, kill, test) runs the image's
// program, as it did when Docker started it.
//
// It uses no ${...}, which Nomad would interpolate in the task's config before the shell sees it. @SLEEP@ is
// replaced by the sleep command and its seconds.
const lingerScript = `nf=$1; shift
if [ -n "$nf" ]; then
  p=
  case $1 in
  */*) [ -f "$1" ] && [ -x "$1" ] && p=$1 ;;
  *) IFS=:; for d in $PATH; do [ -n "$d" ] || d=.; [ -f "$d/$1" ] && [ -x "$d/$1" ] && { p=$d/$1; break; }; done; unset IFS ;;
  esac
  if [ -z "$p" ]; then : >"$nf"; exit 127; fi
  shift; set -- "$p" "$@"
fi
trap 'kill -TERM $child 2>/dev/null' TERM
"$@" &
child=$!
wait $child; code=$?
while kill -0 $child 2>/dev/null; do wait $child; code=$?; done
@SLEEP@
exit $code
`

// lingerArgs is the arguments of a task whose entrypoint is `sh -c` (the shell of the image, or a busybox's): the
// wrapper, its name, notFound (the marker path, or "" for no check) and the command argv. sleep is the command that
// sleeps: "sleep" in an image that has it, "<busybox path> sleep" where the image may not.
func lingerArgs(sleep, notFound string, argv ...string) []string {
	script := strings.Replace(lingerScript, "@SLEEP@", sleep+" "+strconv.Itoa(lingerSeconds), 1)
	return append([]string{script, "caravana", notFound}, argv...)
}

// lingerShell is lingerArgs for the common case: the command is `sh -c script` (sh is the shell's name or path) in an
// image that has `sleep`, and nothing is checked first. The task's entrypoint stays `sh -c`.
func lingerShell(sh, script string) []string {
	return lingerArgs("sleep", "", sh, "-c", script)
}
