package nomadjob

import (
	"strconv"
	"strings"
	"time"
)

// The wrapper of a command Caravana runs in a copy with Nomad's alloc exec: Run a command (feature 020.5)
// and a schedule that runs in a copy (feature 040).
//
// Why. Nomad's Docker driver can answer an exec "exit 0" with no output before the process has started, and
// the command then runs on with its output lost, or with the exit code of another command (lab, 2026-12-06,
// 8 of 320 execs of busybox answered early, 2 of them `sh -c 'exit 3'` answered exit 0; an early answer
// proves nothing, so exit 0 with no output at all is the one answer that can't be taken for a result). The
// backup steps solve it with scripts that mark their start in a result file (sqlite.go, StepInputEnd); the
// user's own command has no script, so it runs through this one, which marks the same way and then runs the
// command as a child. Any output or any other exit code is a real answer, so the marker is the first line on
// stderr: with it the answer is the command's, without it an exit 0 with no output is followed in the result
// file to the command's real exit code (package deploy, RunCommand). An image with no shell can't run the
// wrapper: there Caravana says its result can't be confirmed.
//
// What removes it. Nomad answering an exec only once its process has started.
//
// Like Translate, everything here is pure.

const (
	commandStartedMarker  = "caravana-started"
	commandNoInputMarker  = "caravana-no-input"
	commandExitMarker     = "caravana-exit"
	commandNoResultMarker = "caravana-no-result-file"

	// commandResultPrefix starts the name of a command's result file, which is
	// caravana-run-<unix seconds>-<action id>.result: the script removes the files of
	// earlier runs by the seconds in their names.
	commandResultPrefix = "caravana-run-"
	commandResultSuffix = ".result"

	// commandResultKeep is how long a result file stays before a later run removes it.
	commandResultKeep = 24 * time.Hour
)

// commandScript is the wrapper, a POSIX sh script for `sh -c`. Its arguments are $0 a name, $1 the result file,
// $2 the try number, $3 the cutoff (unix seconds) and the rest the command. Its standard input is the line
// StepInputEnd, which tells that the exec got its input as asked (Nomad can also start a command without it).
//
// It first removes the result files of earlier runs that are older than the cutoff, in the file's own folder,
// never its own. Then it:
//   - without the input end line, marks "caravana-no-input <try>" in the file and as the first line on
//     stderr, and exits 1 without running anything;
//   - marks "caravana-started <try>" in the file, or says "caravana-no-result-file" and exits 1 when it
//     can't write it, and says "caravana-started <try>" as the first line on stderr;
//   - runs the command with no input, looking its program up on PATH as lingerScript does, so a name the shell
//     has as a builtin (echo, kill, test) runs the image's program, and a program that isn't found is left
//     for sh to report (exit 127);
//   - marks "caravana-exit <try> <code>" and exits with the command's code.
//
// The command's own output passes through untouched. Only the marks of the current try count to Caravana, so a
// line left by an earlier try that never ran isn't read as this one's.
const commandScript = `f=$1; try=$2; cutoff=$3; shift 3
rd=${f%/*}
for old in "$rd"/` + commandResultPrefix + `*` + commandResultSuffix + `; do
  [ "$old" != "$f" ] || continue
  t=${old##*/` + commandResultPrefix + `}; t=${t%%-*}
  case $t in ''|*[!0-9]*) continue ;; esac
  [ "$t" -lt "$cutoff" ] && rm -f "$old" 2>/dev/null
done
IFS= read -r line
if [ "$line" != "` + StepInputEnd + `" ]; then
  { echo "` + commandNoInputMarker + ` $try" >> "$f"; } 2>/dev/null
  echo "` + commandNoInputMarker + ` $try" >&2
  exit 1
fi
if ! { echo "` + commandStartedMarker + ` $try" >> "$f"; } 2>/dev/null; then
  echo ` + commandNoResultMarker + ` >&2
  exit 1
fi
echo "` + commandStartedMarker + ` $try" >&2
p=
case $1 in
*/*) ;;
*) IFS=:; for d in $PATH; do [ -n "$d" ] || d=.; [ -f "$d/$1" ] && [ -x "$d/$1" ] && { p=$d/$1; break; }; done; unset IFS ;;
esac
[ -z "$p" ] || { shift; set -- "$p" "$@"; }
"$@" </dev/null
c=$?
{ echo "` + commandExitMarker + ` $try $c" >> "$f"; } 2>/dev/null
exit $c
`

// CommandResultPath is where the wrapper of the command run for the action id, started at now, marks its
// progress: a file in /alloc/data, the one folder of every copy that any user can write. The seconds in the
// name let a later run remove it once it is old (CommandResultCutoff).
func CommandResultPath(id string, now time.Time) string {
	return stepResultDir + "/" + commandResultPrefix + strconv.FormatInt(now.Unix(), 10) + "-" + id + commandResultSuffix
}

// CommandResultFile is CommandResultPath as Caravana reads it through the allocation's file system, whose
// paths start at the allocation directory.
func CommandResultFile(path string) string { return strings.TrimPrefix(path, "/") }

// CommandResultCutoff is the unix time before which a run removes the result files of earlier ones.
func CommandResultCutoff(now time.Time) int64 { return now.Add(-commandResultKeep).Unix() }

// CommandRunArgs is the argv that runs command through the wrapper: sh -c <script> caravana <file> <try>
// <cutoff> <command...>. file is CommandResultPath and try the number of this try (1, 2, ...); its standard
// input is StepInput("").
func CommandRunArgs(file string, try int, cutoff int64, command []string) []string {
	args := []string{"sh", "-c", commandScript, "caravana", file, strconv.Itoa(try), strconv.FormatInt(cutoff, 10)}
	return append(args, command...)
}

// CommandMark is what the first line of an answer's stderr says about the wrapper.
type CommandMark int

const (
	// MarkNone: no marker, so the answer is not the wrapper's.
	MarkNone CommandMark = iota
	// MarkStarted: the wrapper started the command; the answer is the command's own.
	MarkStarted
	// MarkNoInput: the wrapper never got its input and ran nothing.
	MarkNoInput
	// MarkNoResultFile: the wrapper couldn't write its result file and ran nothing.
	MarkNoResultFile
)

// CommandMarkLen is the length of the wrapper's start marker line on stderr for the try numbered try: the room
// Caravana adds to the stderr limit, so the command keeps its whole limit once the line is taken off.
func CommandMarkLen(try int) int {
	return len(commandStartedMarker) + 1 + len(strconv.Itoa(try)) + 1
}

// SplitCommandMark reads the wrapper's marker from the first line of stderr, for the try numbered try, and
// returns what is left of stderr after it. Only the marker of this try counts.
func SplitCommandMark(stderr string, try int) (mark CommandMark, rest string) {
	line, rest, _ := strings.Cut(stderr, "\n")
	switch line {
	case commandStartedMarker + " " + strconv.Itoa(try):
		return MarkStarted, rest
	case commandNoInputMarker + " " + strconv.Itoa(try):
		return MarkNoInput, rest
	case commandNoResultMarker:
		return MarkNoResultFile, rest
	}
	return MarkNone, stderr
}

// CommandMarks is what a result file says about one try.
type CommandMarks struct {
	Started bool
	NoInput bool
	// Exit is the command's exit code, when the try ended.
	Exit *int
}

// ParseCommandResult reads the result file of a command for the try numbered try; the marks of other tries
// (the file may hold those of earlier ones) are ignored.
func ParseCommandResult(text string, try int) CommandMarks {
	var out CommandMarks
	want := strconv.Itoa(try)
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] != want {
			continue
		}
		switch fields[0] {
		case commandStartedMarker:
			out.Started = true
		case commandNoInputMarker:
			out.NoInput = true
		case commandExitMarker:
			if len(fields) == 3 {
				if code, err := strconv.Atoi(fields[2]); err == nil {
					out.Exit = &code
				}
			}
		}
	}
	return out
}
