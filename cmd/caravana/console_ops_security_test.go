package main

// The console-ops-security step of the lab test (feature 069): the SSH and open ports page against real Nomad.
// The lab's node is one Caravana doesn't manage (no agent runs on it), so the page has no reading to show: it
// says why, and still lists what the console knows without one, the ports apps publish on the node. It is in
// its own file because console_ops_server_test.go is long; runConsole lists it after console-ops-server.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// securityPublishedPort is a high port nothing in the lab or on a host uses, and not the 041 gate's.
const securityPublishedPort = 34479

// consoleOpsSecurity (feature 069, quickstart):
//
//  1. an app that publishes a port (TCP and UDP) is deployed and has a running copy on the lab's node;
//  2. the node's SSH and open ports page is a 200 that says, in the designer's words, that the node isn't a
//     server Caravana manages, draws none of the sections that need the agent's reading, and has no form;
//  3. the page lists the published port, once for TCP and once for UDP, as published by the app, going
//     around the firewall, with the note that says so;
//  4. the API says the same: GET /v1/servers/<node>/security has the reason no_agent, no facts, and the
//     published port with its app and service;
//  5. the server page's line under its facts says SSH and open ports aren't read on this node, with no link;
//     an unknown server is a 404 page.
//
// Budget: one deploy.
func (c *console) consoleOpsSecurity(t *testing.T) {
	const appID = "con069a"
	remove := func() {
		if resp, err := c.g.apiRequest(http.MethodDelete, "/v1/apps/"+appID, "", ""); err == nil {
			resp.Body.Close()
		}
	}
	remove() // a leftover from an aborted run, if any
	waitFor(t, appID+"'s Nomad job to be gone", time.Minute, func() bool { return c.jobAbsent(appID) })
	t.Cleanup(func() {
		remove()
		// The next step deploys on this node too: wait until the port is closed and the job gone.
		waitFor(t, appID+"'s Nomad job to be gone again", time.Minute, func() bool { return c.jobAbsent(appID) })
	})
	t.Cleanup(func() { logTail(t, c.g.target) })

	// 1. The app, with its copy running on the lab's node.
	c.deployLabApp(t, appID, publishedEcho(securityPublishedPort))
	waitFor(t, "a running copy of "+appID, time.Minute, func() bool { return len(c.g.runningCopies(t, appID)) == 1 })
	nodes, _, err := c.g.target.Nomad.Nodes().List(nil)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("Nomad's nodes = %v, %v; want the lab's one", nodes, err)
	}
	node := nodes[0].Name
	page := "/ops/servers/" + url.PathEscape(node) + "/ssh-and-ports"
	port := strconv.Itoa(securityPublishedPort)

	// 2. The page says the node isn't managed, and has none of the agent's sections.
	var body string
	waitFor(t, "the page to list the published port", 2*time.Minute, func() bool {
		resp, b := c.get(t, page)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d:\n%.600s", page, resp.StatusCode, pageText(b))
		}
		body = b
		return strings.Contains(pageText(b), port+"/tcp")
	})
	words := pageText(body)
	for _, want := range []string{
		"SSH and open ports", "← " + node,
		"SSH and open ports are read by Caravana's agent on the server. " + node + " isn't a server Caravana manages.",
	} {
		if !strings.Contains(words, want) {
			t.Errorf("the page lacks %q:\n%.800s", want, words)
		}
	}
	for _, no := range []string{`id="ssh"`, `id="fail2ban"`, `id="logins"`, "Last read", "Fail2ban"} {
		if strings.Contains(body, no) || strings.Contains(words, no) {
			t.Errorf("the page of a server with no agent has %q", no)
		}
	}
	for _, no := range []string{"<form", `method="post"`} {
		// The shell around the page has its own controls; the page's own content starts at its head.
		if i := strings.Index(body, `<header class="cv-pagehead">`); i >= 0 && strings.Contains(body[i:], no) {
			t.Errorf("the page has %q: it changes nothing", no)
		}
	}

	// 3. The published port, TCP and UDP, as the app's, going around the firewall.
	for _, proto := range []string{"tcp", "udp"} {
		row := port + "/" + proto + " — — Published by " + appID + "/echo goes around it"
		if !strings.Contains(words, row) {
			t.Errorf("the page lacks the row %q:\n%.1200s", row, words)
		}
	}
	if !strings.Contains(words, "A published port goes around the firewall: Nomad opens it while the app's copy runs, and the app's Compose file sets it.") {
		t.Errorf("the page lacks the note about published ports:\n%.1200s", words)
	}
	if strings.Contains(words, "needs you: ") {
		t.Errorf("a published port is the owner's own choice, not a needs-you row:\n%.1200s", words)
	}

	// 4. The API's answer, the page's one source.
	var sec struct {
		Server  string `json:"server"`
		Managed bool   `json:"managed"`
		Reason  string `json:"reason"`
		SSH     any    `json:"ssh"`
		Ports   []struct {
			Protocol string `json:"protocol"`
			Port     int    `json:"port"`
			Kind     string `json:"kind"`
			App      string `json:"app"`
			Service  string `json:"service"`
			Firewall string `json:"firewall"`
			Open     bool   `json:"open"`
			NeedsYou bool   `json:"needsYou"`
		} `json:"ports"`
		PublishedUnavailable bool `json:"publishedUnavailable"`
	}
	c.g.getJSON(t, "/v1/servers/"+url.PathEscape(node)+"/security", &sec)
	if sec.Server != node || sec.Managed || sec.Reason != "no_agent" || sec.SSH != nil || sec.PublishedUnavailable {
		t.Errorf("the API's answer = %+v, want %s unmanaged with the reason no_agent, no facts and Nomad read", sec, node)
	}
	got := map[string]bool{}
	for _, p := range sec.Ports {
		if p.Port != securityPublishedPort {
			continue
		}
		got[p.Protocol] = true
		if p.Kind != "published" || p.App != appID || p.Service != "echo" || p.Firewall != "bypassed" || !p.Open || p.NeedsYou {
			t.Errorf("the published port = %+v, want it published by %s/echo, going around the firewall, open and not needs-you", p, appID)
		}
	}
	if !got["tcp"] || !got["udp"] {
		t.Errorf("the API's ports = %+v, want %s over TCP and UDP", sec.Ports, port)
	}

	// 5. The server page's line, and a 404 page.
	_, server := c.get(t, "/ops/servers/"+url.PathEscape(node))
	if !strings.Contains(pageText(server), "SSH and open ports aren't read on this server: Caravana doesn't manage it.") ||
		strings.Contains(server, "/ssh-and-ports") {
		t.Errorf("the server page's line under its facts isn't the one for a server that isn't managed:\n%.800s", pageText(server))
	}
	if resp, b := c.get(t, "/ops/servers/nope/ssh-and-ports"); resp.StatusCode != http.StatusNotFound || !strings.Contains(pageText(b), "No server called nope") {
		t.Errorf("GET /ops/servers/nope/ssh-and-ports = %d, want a 404 page:\n%.400s", resp.StatusCode, pageText(b))
	}
}
