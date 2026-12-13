package api

import (
	"net/http"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// Server security (feature 069, specs/069-server-security/contracts/api.md): what a server's agent read of
// its SSH settings, Fail2ban, open ports, firewall and SSH logins, as the console understands it. Owners and
// admins only (the access rules), never a deploy token (the scope middleware's default deny: the route is not
// in scopeRules). The answer holds addresses and user names, so it is `no-store`.

// serverSecurityJSON is schema ServerSecurity. ssh, fail2ban, firewall and logins are null when the server
// has no facts (reason says why); ports is never null.
type serverSecurityJSON struct {
	Server               string              `json:"server"`
	Managed              bool                `json:"managed"`
	Reason               string              `json:"reason"`
	LastReport           *time.Time          `json:"lastReport"`
	Stale                bool                `json:"stale"`
	ReadAt               *time.Time          `json:"readAt"`
	SSH                  *securitySSHJSON    `json:"ssh"`
	Fail2ban             *fail2banJSON       `json:"fail2ban"`
	Firewall             *firewallJSON       `json:"firewall"`
	Ports                []securityPortJSON  `json:"ports"`
	PortsError           string              `json:"portsError"`
	PortsTruncated       bool                `json:"portsTruncated"`
	PublishedUnavailable bool                `json:"publishedUnavailable"`
	Logins               *securityLoginsJSON `json:"logins"`
}

type securitySSHJSON struct {
	Known                  bool   `json:"known"`
	Error                  string `json:"error"`
	PasswordLogin          bool   `json:"passwordLogin"`
	PasswordAuthentication bool   `json:"passwordAuthentication"`
	KeyboardInteractive    bool   `json:"keyboardInteractive"`
	UsePAM                 bool   `json:"usePam"`
	RootLogin              string `json:"rootLogin"`
	MaxAuthTries           int    `json:"maxAuthTries"`
	KeyLogin               bool   `json:"keyLogin"`
	Ports                  []int  `json:"ports"`
}

type fail2banJSON struct {
	State string     `json:"state"`
	Error string     `json:"error"`
	Jails []jailJSON `json:"jails"`
}

type jailJSON struct {
	Name            string   `json:"name"`
	CurrentlyFailed int64    `json:"currentlyFailed"`
	TotalFailed     int64    `json:"totalFailed"`
	CurrentlyBanned int64    `json:"currentlyBanned"`
	TotalBanned     int64    `json:"totalBanned"`
	Banned          []string `json:"banned"`
	BannedMore      int64    `json:"bannedMore"`
}

type firewallJSON struct {
	State           string `json:"state"`
	Error           string `json:"error"`
	DefaultIncoming string `json:"defaultIncoming"`
	Truncated       bool   `json:"truncated"`
}

// securityPortJSON is schema SecurityPort. app and service name the app that publishes a published port (the
// app's ID, as everywhere in the API); they are empty for any other.
type securityPortJSON struct {
	Protocol  string   `json:"protocol"`
	Port      int      `json:"port"`
	Addresses []string `json:"addresses"`
	Process   string   `json:"process"`
	Kind      string   `json:"kind"`
	App       string   `json:"app,omitempty"`
	Service   string   `json:"service,omitempty"`
	Firewall  string   `json:"firewall"`
	Open      bool     `json:"open"`
	NeedsYou  bool     `json:"needsYou"`
	Database  bool     `json:"database,omitempty"`
}

type securityLoginsJSON struct {
	Error     string               `json:"error"`
	Accepted  []securityLoginJSON  `json:"accepted"`
	Failed    int64                `json:"failed"`
	FailedTop []securityFailedJSON `json:"failedTop"`
	Truncated bool                 `json:"truncated"`
}

type securityLoginJSON struct {
	At     time.Time `json:"at"`
	User   string    `json:"user"`
	Method string    `json:"method"`
	From   string    `json:"from"`
}

type securityFailedJSON struct {
	From  string `json:"from"`
	Count int64  `json:"count"`
}

func toServerSecurityJSON(v service.ServerSecurityView) serverSecurityJSON {
	out := serverSecurityJSON{
		Server: v.Server, Managed: v.Managed, Reason: v.Reason, LastReport: timePtr(v.LastReport), Stale: v.Stale,
		ReadAt: timePtr(v.ReadAt), Ports: make([]securityPortJSON, 0, len(v.Ports)), PortsError: v.PortsError,
		PortsTruncated: v.PortsTruncated, PublishedUnavailable: v.PublishedUnavailable,
	}
	if s := v.SSH; s != nil {
		out.SSH = &securitySSHJSON{Known: s.Known, Error: s.Error, PasswordLogin: s.PasswordLogin,
			PasswordAuthentication: s.PasswordAuthentication, KeyboardInteractive: s.KeyboardInteractive, UsePAM: s.UsePAM,
			RootLogin: s.RootLogin, MaxAuthTries: s.MaxAuthTries, KeyLogin: s.KeyLogin, Ports: nonNil(s.Ports)}
	}
	if f := v.Fail2ban; f != nil {
		out.Fail2ban = &fail2banJSON{State: f.State, Error: f.Error, Jails: make([]jailJSON, 0, len(f.Jails))}
		for _, j := range f.Jails {
			out.Fail2ban.Jails = append(out.Fail2ban.Jails, jailJSON{Name: j.Name, CurrentlyFailed: j.CurrentlyFailed,
				TotalFailed: j.TotalFailed, CurrentlyBanned: j.CurrentlyBanned, TotalBanned: j.TotalBanned,
				Banned: nonNil(j.Banned), BannedMore: j.BannedMore})
		}
	}
	if f := v.Firewall; f != nil {
		out.Firewall = &firewallJSON{State: f.State, Error: f.Error, DefaultIncoming: f.DefaultIncoming, Truncated: f.Truncated}
	}
	for _, p := range v.Ports {
		out.Ports = append(out.Ports, securityPortJSON{Protocol: p.Protocol, Port: p.Port, Addresses: nonNil(p.Addresses),
			Process: p.Process, Kind: p.Kind, App: p.AppID, Service: p.Service, Firewall: p.Firewall, Open: p.Open,
			NeedsYou: p.NeedsYou, Database: p.Database})
	}
	if l := v.Logins; l != nil {
		out.Logins = &securityLoginsJSON{Error: l.Error, Accepted: make([]securityLoginJSON, 0, len(l.Accepted)), Failed: l.Failed,
			FailedTop: make([]securityFailedJSON, 0, len(l.FailedTop)), Truncated: l.Truncated}
		for _, a := range l.Accepted {
			out.Logins.Accepted = append(out.Logins.Accepted, securityLoginJSON{At: a.At.UTC(), User: a.User, Method: a.Method, From: a.From})
		}
		for _, f := range l.FailedTop {
			out.Logins.FailedTop = append(out.Logins.FailedTop, securityFailedJSON{From: f.From, Count: f.Count})
		}
	}
	return out
}

// getServerSecurity answers GET /v1/servers/{name}/security.
func (s *server) getServerSecurity(w http.ResponseWriter, r *http.Request) error {
	noStore(w)
	v, err := s.svc.ServerSecurity(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, toServerSecurityJSON(v))
	return nil
}
