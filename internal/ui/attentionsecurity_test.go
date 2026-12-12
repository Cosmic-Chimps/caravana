package ui

import (
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// The two security kinds of a server (feature 069, designer R26-R29): their words, their action and the
// banners of the server page.

func TestSecurityItemRows(t *testing.T) {
	s := newConsoleEnv(t).Server
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	pw := service.AttentionItem{Kind: service.AttentionSSHPasswordLogin, Server: "hel-1", Level: "warning", When: now}
	row := s.attentionRow(now, pw, places{}, nil)
	if got := monoWords(row.Text); got != "SSH on [hel-1] accepts password logins." {
		t.Errorf("password words = %q", got)
	}
	if row.Mark != "warning" || row.Action != "Open SSH and ports" || row.Href != "/ops/servers/hel-1/ssh-and-ports#ssh" {
		t.Errorf("password row = %+v", row)
	}

	open := service.AttentionItem{Kind: service.AttentionServerPortOpen, Server: "hel-1", Level: "warning", When: now,
		Ports: []service.AttentionPort{{Port: 5432, Protocol: "tcp", Process: "postgres"}}}
	row = s.attentionRow(now, open, places{}, nil)
	if got := monoWords(row.Text); got != "Port [5432/tcp] ([postgres]) on [hel-1] is open to the internet, and it isn't Caravana's or an app's." {
		t.Errorf("one port = %q", got)
	}
	if row.Mark != "warning" || row.Action != "Open SSH and ports" || row.Href != "/ops/servers/hel-1/ssh-and-ports#ports" {
		t.Errorf("port row = %+v", row)
	}
	for _, p := range row.Text {
		if p.Mono && !p.Nowrap {
			t.Errorf("the mono part %q can break", p.Text)
		}
	}
	open.Ports = []service.AttentionPort{{Port: 5432, Protocol: "tcp"}, {Port: 6379, Protocol: "tcp"}, {Port: 8080, Protocol: "tcp"}}
	if got := monoWords(s.attentionRow(now, open, places{}, nil).Text); got != "3 ports on [hel-1] are open to the internet, and none of them is Caravana's or an app's: [5432/tcp], [6379/tcp] and [8080/tcp]." {
		t.Errorf("three ports = %q", got)
	}
	open.Ports, open.PortsMore = open.Ports[:3], 2
	if got := monoWords(s.attentionRow(now, open, places{}, nil).Text); got != "5 ports on [hel-1] are open to the internet, and none of them is Caravana's or an app's: [5432/tcp], [6379/tcp], [8080/tcp] and 2 more." {
		t.Errorf("more than three ports = %q", got)
	}
}

// A server's page draws the two items of that server as banners, and no other server's; the local server's
// page draws none of a remote one's.
func TestSecurityItemsAreBannersOfTheirServer(t *testing.T) {
	s := newConsoleEnv(t).Server
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	att := service.Attention{Items: []service.AttentionItem{
		{Kind: service.AttentionSSHPasswordLogin, Server: "hel-1", Level: "warning"},
		{Kind: service.AttentionServerPortOpen, Server: "hel-1", Level: "warning", Ports: []service.AttentionPort{{Port: 5432, Protocol: "tcp"}}},
		{Kind: service.AttentionSSHPasswordLogin, Server: "fsn-2", Level: "warning"},
	}}
	if got := s.hostItemsFor(now, att, "hel-1", true); len(got) != 2 || got[0].Mark != "warning" || got[0].Href != "/ops/servers/hel-1/ssh-and-ports#ssh" {
		t.Errorf("hel-1's banners = %+v", got)
	}
	if got := s.hostItemsFor(now, att, "fsn-2", false); len(got) != 1 {
		t.Errorf("fsn-2's banners = %+v", got)
	}
	if got := s.hostItemsFor(now, att, "other", false); len(got) != 0 {
		t.Errorf("another server's banners = %+v", got)
	}
}
