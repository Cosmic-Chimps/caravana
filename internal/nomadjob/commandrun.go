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
// Stopping. Nomad never stops a command whose exec reached its deadline: it runs on in the copy (lab,
// 2026-12-07). So the wrapper also marks its session, and stopScript, run by a second exec, signals and counts
// the processes of that session. Each exec of Nomad's runs as a session of its own, so the wrapper's shell is its
// session's leader (its session id is its own PID), and everything the command starts, a grandchild left behind
// by a parent that died included, keeps that session id. Linux does not give a PID number to a new process while
// any process still has it as its session id, so the processes whose session id is the wrapper's PID are exactly
// the wrapper and the command's, with no risk of signalling an unrelated process that was given the same
// number. One process is not enough to signal: TERM sent to "sh -c 'a; b'" leaves b running. The session is
// marked before the wrapper reads its input, because Nomad can start the wrapper with its input open and never
// delivered (lab, 2026-12-11, task pgrh): it then sits at its read, marks no start, and a stop that needed the
// start mark could neither stop nor prove anything. A wrapper that never marked its start has not run the
// command, and it is the only process that could, so the stop of such a try signals and counts the wrapper
// itself too (stopScript's leader argument), and finding none left proves the command never ran and never will.
// The stop is proven like every other exec step: it marks what it found in the result file and on stdout, and
// its input ends with StepInputEnd (package deploy, stopCommand).
//
// Like Translate, everything here is pure.

const (
	commandStartedMarker  = "caravana-started"
	commandNoInputMarker  = "caravana-no-input"
	commandExitMarker     = "caravana-exit"
	commandNoResultMarker = "caravana-no-result-file"
	commandSessionMarker  = "caravana-session"
	stopMarker            = "caravana-stop"
	stopNoInputMarker     = "caravana-stop-no-input"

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
//   - when it is the leader of its session (the exec runs it as one, and a shell that isn't one has nothing to
//     be told apart by), marks "caravana-session <try> <its PID>" in the file, which is what the stop of
//     stopScript needs, and does it before it waits for its input, so that a wrapper stuck there can be
//     stopped. It reads /proc/$$/stat without starting a process: the fields after the last ") " (the
//     program's name, which may hold spaces and parentheses) are the state, the parent, the group and the
//     session. The read is in a function, so the command's own arguments ("$@") stay as they are, and a
//     failure (no /proc) only leaves the line out;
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
mark_session() {
  { read -r st < /proc/$$/stat; } 2>/dev/null || return 0
  set -- ${st##*) }
  [ "$4" = "$$" ] || return 0
  { echo "` + commandSessionMarker + ` $try $$" >> "$f"; } 2>/dev/null
  return 0
}
mark_session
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

// stopScript is the stop of a command that ran past its limit, a POSIX sh script for `sh -c`. Its arguments are
// $0 a name, $1 the command's result file, $2 the try number, $3 the session (the wrapper's PID, from its
// "caravana-session" line), $4 the round, $5 the signal (TERM, KILL, or 0, which only counts) and $6 the leader:
// 1 counts and signals the wrapper itself (the process whose PID is $3) like the command's processes, 0 leaves
// it out. A try whose wrapper marked its start has the command running and the wrapper waiting for it, and the
// wrapper's own end is the command's exit mark, so it is left out; a try that marked no start (the wrapper is
// stuck reading input that never came) has no command, and the wrapper is the only process of the session
// that could start one, so it is counted and signalled, and a count that finds none proves the command never
// ran. The wrapper's PID can't have been given to another process while any process of the session lives, the
// wrapper included. A round after the session has emptied relies, as every round does, on PIDs not wrapping
// round within the stop's few seconds, which would take the whole PID range. Its standard input is the line
// StepInputEnd, as the wrapper's is.
//
// Without the input end line it marks "caravana-stop-no-input <try> <round>" in the file and on stdout and exits
// 1: it did nothing, and is run again. Otherwise it walks /proc, and for each process whose session id is $3,
// the wrapper apart unless $6 is 1, and zombies left out, counts it and sends it the signal. It then marks
// "caravana-stop <try> <round> <n>" in the file and on stdout, n being the processes of the run found before it
// signalled, and exits 0. A process that ends while it is read is skipped. It runs again without harm: it only
// signals the processes of the one session. Each round has its own number so that a mark an early-answered exec
// leaves in the file late is never read as a later round's. It uses the shell's builtins only, as the image may
// have nothing else, and a machine without /proc counts none.
const stopScript = `f=$1; try=$2; sid=$3; round=$4; sig=$5; lead=$6
IFS= read -r line
if [ "$line" != "` + StepInputEnd + `" ]; then
  { echo "` + stopNoInputMarker + ` $try $round" >> "$f"; } 2>/dev/null
  echo "` + stopNoInputMarker + ` $try $round"
  exit 1
fi
n=0
for d in /proc/[0-9]*; do
  { read -r st < "$d/stat"; } 2>/dev/null || continue
  set -- ${st##*) }
  [ "$4" = "$sid" ] || continue
  pid=${d#/proc/}
  [ "$pid" != "$sid" ] || [ "$lead" = 1 ] || continue
  case $1 in Z|X) continue ;; esac
  n=$((n+1))
  [ "$sig" = 0 ] || kill -"$sig" "$pid" 2>/dev/null
done
{ echo "` + stopMarker + ` $try $round $n" >> "$f"; } 2>/dev/null
echo "` + stopMarker + ` $try $round $n"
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

// StopCommandArgs is the argv that runs the stop for the try numbered try, whose wrapper's session is session: sh
// -c <script> caravana <file> <try> <session> <round> <signal> <leader>. signal is "TERM", "KILL" or "0" (count
// only); leader says whether the wrapper itself is counted and signalled with the command's processes, which is
// for a try that marked no start (see stopScript). Its standard input is StepInput(""). round numbers the exec,
// 1, 2, ..., and is never used twice for a try.
func StopCommandArgs(file string, try, session, round int, signal string, leader bool) []string {
	lead := "0"
	if leader {
		lead = "1"
	}
	return []string{"sh", "-c", stopScript, "caravana", file, strconv.Itoa(try), strconv.Itoa(session), strconv.Itoa(round), signal, lead}
}

// IsStopArgs says whether args are those of StopCommandArgs, so a fake of Nomad can tell the stop of a command
// from the wrapper, whose arguments have the same shape.
func IsStopArgs(args []string) bool {
	return len(args) == 10 && args[0] == "sh" && args[1] == "-c" && args[2] == stopScript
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
	// Session is the wrapper's PID, which is the session id of the command's processes (StopCommandArgs); 0 when
	// the wrapper marked none (no /proc, or its shell was not the leader of its session). The wrapper marks it
	// before it reads its input, so a try with no start mark may have one.
	Session int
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
		case commandSessionMarker:
			if len(fields) == 3 {
				if pid, err := strconv.Atoi(fields[2]); err == nil && pid > 0 {
					out.Session = pid
				}
			}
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

// StopMarks is what a text (the stop script's stdout, or the result file) says about one round of a stop.
type StopMarks struct {
	// Found says the round's mark is there; Left is the number of processes of the run it found before it
	// signalled.
	Found bool
	Left  int
	// NoInput says the script never got its input: it did nothing, and the round is run again.
	NoInput bool
}

// ParseStopMarks reads the marks of the round numbered round of the try numbered try; the marks of other
// tries and rounds (the file holds those of all of them) are ignored.
func ParseStopMarks(text string, try, round int) StopMarks {
	var out StopMarks
	wantTry, wantRound := strconv.Itoa(try), strconv.Itoa(round)
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != wantTry || fields[2] != wantRound {
			continue
		}
		switch {
		case fields[0] == stopNoInputMarker && len(fields) == 3:
			out.NoInput = true
		case fields[0] == stopMarker && len(fields) == 4:
			if n, err := strconv.Atoi(fields[3]); err == nil && n >= 0 {
				out.Found, out.Left = true, n
			}
		}
	}
	return out
}
