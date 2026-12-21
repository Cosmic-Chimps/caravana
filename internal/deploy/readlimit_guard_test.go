package deploy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

// notLimited names every exported method of *Deployer that is not on the request's Nomad clock, with the reason
// it needs none. A method that reads Nomad for a console page or an API GET takes the clock (limitRead); a new
// one fails TestEveryDeployerMethodTakesTheReadLimitOrSaysWhy until it does or is named here with a reason that
// is true. The reasons are the constants below, so a method that moves from one kind to another is a visible edit.
const (
	unlimitedWrite      = "writes to Nomad (a job, a variable, a node, a volume): only posts and background passes call it, and they carry no clock"
	unlimitedStep       = "runs a step in a copy or a one-off job and follows its marker on its own deadline: only a post or a background pass calls it"
	unlimitedBackground = "reads Nomad for a post or a background pass that carries no clock, never for a GET"
	unlimitedPure       = "makes no Nomad call: it builds or checks a value in memory"
	unlimitedRegistry   = "asks the image registry, not Nomad, on its own image timeout"
)

var notLimited = map[string]string{
	"DeleteACMEIssuer":                unlimitedWrite,
	"DeleteAppJobs":                   unlimitedWrite,
	"DeleteBackupSecret":              unlimitedWrite,
	"DeleteCertificate":               unlimitedWrite,
	"DeleteDNSZoneToken":              unlimitedWrite,
	"DeleteGitAccess":                 unlimitedWrite,
	"DeleteGitAccessOfApp":            unlimitedWrite,
	"DeleteHostVolume":                unlimitedWrite,
	"DeleteNotificationSecret":        unlimitedWrite,
	"DeleteRegistrySecret":            unlimitedWrite,
	"DeleteSecretProviderCredentials": unlimitedWrite,
	"ForceBackup":                     unlimitedWrite,
	"ImportVariables":                 unlimitedWrite,
	"MoveCopy":                        unlimitedWrite,
	"OrderCertificates":               unlimitedWrite,
	"Purge":                           unlimitedWrite,
	"PurgeBackupCopy":                 unlimitedWrite,
	"PurgeBuild":                      unlimitedWrite,
	"PurgeScan":                       unlimitedWrite,
	"PurgeScanJobs":                   unlimitedWrite,
	"PurgeScheduleRun":                unlimitedWrite,
	"RemoveArchive":                   unlimitedWrite,
	"RestartCopy":                     unlimitedWrite,
	"SaveACMEIssuer":                  unlimitedWrite,
	"SaveBackupSecret":                unlimitedWrite,
	"SaveCertificate":                 unlimitedWrite,
	"SaveDNSZoneToken":                unlimitedWrite,
	"SaveGitAccess":                   unlimitedWrite,
	"SaveNotificationSecret":          unlimitedWrite,
	"SaveRegistrySecret":              unlimitedWrite,
	"SaveSecretProviderCredentials":   unlimitedWrite,
	"Scale":                           unlimitedWrite,
	"SetConsoleHosts":                 unlimitedWrite,
	"SetNodeEligible":                 unlimitedWrite,
	"SetNodeLabels":                   unlimitedWrite,
	"StartApp":                        unlimitedWrite,
	"StartBackupCopy":                 unlimitedWrite,
	"StopApp":                         unlimitedWrite,
	"StopBuild":                       unlimitedWrite,
	"StopScan":                        unlimitedWrite,
	"StopScheduleRun":                 unlimitedWrite,
	"WriteVolumeVariable":             unlimitedWrite,
	"OpenSearchClean":                 unlimitedStep,
	"OpenSearchDownload":              unlimitedStep,
	"OpenSearchPrepare":               unlimitedStep,
	"OpenSearchRestore":               unlimitedStep,
	"OpenSearchSnapshot":              unlimitedStep,
	"OpenSearchUpload":                unlimitedStep,
	"SQLiteCopy":                      unlimitedStep,
	"SQLiteDownload":                  unlimitedStep,
	"SQLiteStage":                     unlimitedStep,
	"SQLiteUpload":                    unlimitedStep,
	"BuildResult":                     unlimitedBackground,
	"FindVersion":                     unlimitedBackground,
	"RolloutOutcome":                  unlimitedBackground,
	"ScanResult":                      unlimitedBackground,
	"StopDuration":                    unlimitedBackground,
	"VolumeResult":                    unlimitedBackground,
	"WaitRequestRendered":             unlimitedBackground,
	"BuildImages":                     unlimitedPure,
	"BuildJob":                        unlimitedPure,
	"Export":                          unlimitedPure,
	"HelperImages":                    unlimitedPure,
	"Reserved":                        unlimitedPure,
	"ScanImage":                       unlimitedPure,
	"ScanJob":                         unlimitedPure,
	"ScheduleRunJob":                  unlimitedPure,
	"SiteImage":                       unlimitedPure,
	"Validate":                        unlimitedPure,
	"CheckDigests":                    unlimitedRegistry,
	"ListTags":                        unlimitedRegistry,
	"Resolve":                         unlimitedRegistry,
	"ResolveImage":                    unlimitedRegistry,
	"ResolveWith":                     unlimitedRegistry,
	"TestRegistry":                    unlimitedRegistry,
	"Exec":                            "a command in a copy, on the caller's own deadline",
	"FollowEvents":                    "Nomad's event stream: it runs for as long as Caravana does",
	"NomadDiscovery":                  "the public discovery documents: one read on a timeout of its own (discoveryTimeout)",
	"OpenTerminal":                    "a terminal that lasts as long as the person keeps it open",
	"RunCommand":                      "a command in a copy, on the caller's own deadline",
	"WaitCopyMoved":                   "waits for a replacement copy on the deadline of its context (a move is a post)",
	"WaitCopyRestarted":               "waits for a restarted copy on the deadline of its context (a restart is a post)",
}

// The read limit is only as good as its coverage (75bk): a Deployer method that reads Nomad for a GET and
// forgets limitRead brings back the page that loads until the browser gives up. This walks the package's
// source and names every exported method of *Deployer that is not on the clock and not listed with a reason.
// A method is on the clock when it calls limitRead, or calls a method of *Deployer that is (a reader that
// goes through readVariableIfAny or Nodes is limited by them): that is why the guard ends at the first call
// that is limited, and why a method with one limited call and another that is not is the review's to catch.
func TestEveryDeployerMethodTakesTheReadLimitOrSaysWhy(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	calls := map[string]map[string]bool{} // method of *Deployer -> the methods of *Deployer it calls
	direct := map[string]bool{}           // methods that call limitRead
	exported := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Body == nil {
				continue
			}
			recv, ok := deployerReceiver(fn.Recv)
			if !ok {
				continue
			}
			m := fn.Name.Name
			if fn.Name.IsExported() {
				exported[m] = true
			}
			calls[m] = map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					if fun.Name == "limitRead" {
						direct[m] = true
					}
				case *ast.SelectorExpr:
					if id, ok := fun.X.(*ast.Ident); ok && id.Name == recv {
						calls[m][fun.Sel.Name] = true
					}
				}
				return true
			})
		}
	}
	limited := map[string]bool{}
	for m := range direct {
		limited[m] = true
	}
	for changed := true; changed; {
		changed = false
		for m, callees := range calls {
			if limited[m] {
				continue
			}
			for c := range callees {
				if limited[c] {
					limited[m], changed = true, true
					break
				}
			}
		}
	}
	var missing []string
	for name := range exported {
		if !limited[name] && notLimited[name] == "" {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("these exported methods of *Deployer are not on the read clock (no limitRead, no call to a method that has it) "+
			"and not in notLimited with a reason: give them ctx, done := limitRead(ctx), or say why they need none:\n  %s",
			strings.Join(missing, "\n  "))
	}
	// An entry that has gone stale hides the next method of that name.
	for name, why := range notLimited {
		switch {
		case !exported[name]:
			t.Errorf("notLimited names %s, which is not an exported method of *Deployer any more", name)
		case limited[name]:
			t.Errorf("notLimited names %s (%s), but it is on the clock now: remove the entry", name, why)
		}
	}
}

// deployerReceiver is the name of the receiver of a method of *Deployer.
func deployerReceiver(recv *ast.FieldList) (string, bool) {
	if len(recv.List) != 1 || len(recv.List[0].Names) != 1 {
		return "", false
	}
	star, ok := recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return "", false
	}
	id, ok := star.X.(*ast.Ident)
	if !ok || id.Name != "Deployer" {
		return "", false
	}
	return recv.List[0].Names[0].Name, true
}
