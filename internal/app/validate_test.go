package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var testDigest = "ghcr.io/acme/shop@sha256:" + strings.Repeat("a", 64)

// validApp is a web service with a domain plus a worker without ports.
// Index paths in the cases below assume web is services[0], worker services[1].
func validApp() App {
	return App{
		ID:     "shop",
		Name:   "Shop",
		Source: Source{Kind: SourceImage},
		Services: []Service{
			{
				Name:    "web",
				Image:   "ghcr.io/acme/shop:main",
				Ports:   []Port{{Name: "http", ContainerPort: 8080}},
				Domains: []Domain{{Host: "shop.example.com", Port: "http"}},
				Health:  &HealthCheck{Path: "/healthz"},
			},
			{
				Name:    "worker",
				Image:   "ghcr.io/acme/shop:main",
				Command: "/app/worker",
			},
		},
	}
}

func validDeployment() Deployment {
	return Deployment{
		ID:      "d1",
		Trigger: TriggerManual,
		Digests: map[string]string{"web": testDigest, "worker": testDigest},
	}
}

func TestValidate(t *testing.T) {
	sha := "@sha256:" + strings.Repeat("a", 64)

	tests := []struct {
		name      string
		mutate    func(a *App, d *Deployment)
		wantField string // empty means valid
	}{
		// Valid input.
		{"valid", func(a *App, d *Deployment) {}, ""},
		{"valid registry with port", func(a *App, d *Deployment) { d.Digests["web"] = "localhost:5000/shop" + sha }, ""},
		{"valid docker hub digest", func(a *App, d *Deployment) { d.Digests["web"] = "traefik/whoami" + sha }, ""},
		{"valid single-label host", func(a *App, d *Deployment) { a.Services[0].Domains[0].Host = "localhost" }, ""},
		{"valid args without command", func(a *App, d *Deployment) {
			a.Services[1].Command = ""
			a.Services[1].Args = []string{"--once"}
		}, ""},
		{"valid entrypoint", func(a *App, d *Deployment) { a.Services[1].Entrypoint = []string{"/bin/sh", "-c"} }, ""},
		{"valid entrypoint at the limits", func(a *App, d *Deployment) {
			a.Services[1].Entrypoint = make([]string, 64)
			for i := range a.Services[1].Entrypoint {
				a.Services[1].Entrypoint[i] = strings.Repeat("a", 4096)
			}
		}, ""},
		{"valid webhook trigger", func(a *App, d *Deployment) { d.Trigger = TriggerWebhook }, ""},
		{"valid console trigger", func(a *App, d *Deployment) { d.Trigger = TriggerConsole }, ""},
		{"valid restore trigger", func(a *App, d *Deployment) { d.Trigger = TriggerRestore }, ""},
		{"valid auto update trigger", func(a *App, d *Deployment) { d.Trigger = TriggerAutoUpdate }, ""},
		{"valid replicas", func(a *App, d *Deployment) { a.Services[0].Replicas = new(3) }, ""},
		{"valid empty name", func(a *App, d *Deployment) { a.Name = "" }, ""},
		{"valid TCP check on only port", func(a *App, d *Deployment) {
			a.Services[0].Domains = nil
			a.Services[0].Health = &HealthCheck{}
		}, ""},
		{"valid check on second port", func(a *App, d *Deployment) {
			a.Services[0].Ports = append(a.Services[0].Ports, Port{Name: "metrics", ContainerPort: 9100})
			a.Services[0].Health.Port = "metrics"
		}, ""},

		// App.
		{"id empty", func(a *App, d *Deployment) { a.ID = "" }, "id"},
		{"id uppercase", func(a *App, d *Deployment) { a.ID = "Shop" }, "id"},
		{"id leading hyphen", func(a *App, d *Deployment) { a.ID = "-shop" }, "id"},
		{"id underscore", func(a *App, d *Deployment) { a.ID = "shop_1" }, "id"},
		{"id too long", func(a *App, d *Deployment) { a.ID = strings.Repeat("a", 64) }, "id"},
		{"name with NUL", func(a *App, d *Deployment) { a.Name = "bad\x00name" }, "name"},
		{"name with newline", func(a *App, d *Deployment) { a.Name = "line\nbreak" }, "name"},
		{"source kind empty", func(a *App, d *Deployment) { a.Source.Kind = "" }, "source.kind"},
		{"no services", func(a *App, d *Deployment) { a.Services = nil }, "services"},

		// Service name and image.
		{"service name empty", func(a *App, d *Deployment) { a.Services[0].Name = "" }, "services[0].name"},
		{"service name uppercase", func(a *App, d *Deployment) { a.Services[0].Name = "Web" }, "services[0].name"},
		{"service name duplicate", func(a *App, d *Deployment) { a.Services[1].Name = "web" }, "services[1].name"},
		{"app and service name too long", func(a *App, d *Deployment) {
			a.ID = strings.Repeat("a", 40)
			a.Services[0].Name = strings.Repeat("b", 30)
		}, "services[0].name"},
		{"image empty", func(a *App, d *Deployment) { a.Services[0].Image = "" }, "services[0].image"},
		{"image with space", func(a *App, d *Deployment) { a.Services[0].Image = "ghcr.io/acme/shop main" }, "services[0].image"},

		// Replicas and resources.
		{"replicas zero", func(a *App, d *Deployment) { a.Services[0].Replicas = new(0) }, "services[0].replicas"},
		{"replicas negative", func(a *App, d *Deployment) { a.Services[0].Replicas = new(-1) }, "services[0].replicas"},
		{"cpu negative", func(a *App, d *Deployment) { a.Services[0].Resources.CPUMHz = -1 }, "services[0].resources.cpuMHz"},
		{"memory negative", func(a *App, d *Deployment) { a.Services[0].Resources.MemoryMB = -1 }, "services[0].resources.memoryMB"},
		{"memory ceiling negative", func(a *App, d *Deployment) { a.Services[0].Resources.MemoryMaxMB = -1 }, "services[0].resources.memoryMaxMB"},
		{"reservation above the ceiling", func(a *App, d *Deployment) {
			a.Services[0].Resources = Resources{MemoryMB: 512, MemoryMaxMB: 256}
		}, "services[0].resources.memoryMB"},

		// Stop timeout.
		{"stop timeout negative", func(a *App, d *Deployment) { a.Services[0].StopTimeout = -1 }, "services[0].stopTimeout"},
		{"stop timeout over the cap", func(a *App, d *Deployment) { a.Services[0].StopTimeout = MaxStopTimeout + 1 }, "services[0].stopTimeout"},

		// Entrypoint.
		{"entrypoint with an empty item", func(a *App, d *Deployment) { a.Services[1].Entrypoint = []string{"sh", ""} }, "services[1].entrypoint[1]"},
		{"entrypoint item too long", func(a *App, d *Deployment) {
			a.Services[1].Entrypoint = []string{strings.Repeat("a", 4097)}
		}, "services[1].entrypoint[0]"},
		{"entrypoint item with NUL", func(a *App, d *Deployment) { a.Services[1].Entrypoint = []string{"a\x00b"} }, "services[1].entrypoint[0]"},
		{"entrypoint with too many items", func(a *App, d *Deployment) {
			a.Services[1].Entrypoint = make([]string, 65)
			for i := range a.Services[1].Entrypoint {
				a.Services[1].Entrypoint[i] = "a"
			}
		}, "services[1].entrypoint"},

		// Identities.
		{"valid identities", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{
				{Name: "bella", Audience: []string{"bella-spiffe/env-1"}},
				{Name: "api_2", Audience: []string{"a", "b"}, TTLSeconds: 60},
				{Name: "long", Audience: []string{strings.Repeat("a", 255)}, TTLSeconds: 86400},
			}
		}, ""},
		{"identity name empty", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity name uppercase", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "Bella", Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity name starts with a digit", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "1a", Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity name with a dash", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a-b", Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity name too long", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a" + strings.Repeat("b", 30), Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity named default", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "default", Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity name with vault prefix", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "vault_x", Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity name with consul prefix", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "consul_x", Audience: []string{"x"}}}
		}, "services[1].identities[0].name"},
		{"identity name duplicate", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{"x"}}, {Name: "a", Audience: []string{"y"}}}
		}, "services[1].identities[1].name"},
		{"identity without audience", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a"}}
		}, "services[1].identities[0].audience"},
		{"identity with too many audiences", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{"1", "2", "3", "4", "5"}}}
		}, "services[1].identities[0].audience"},
		{"identity audience empty", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{""}}}
		}, "services[1].identities[0].audience"},
		{"identity audience with a space", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{"a b"}}}
		}, "services[1].identities[0].audience"},
		{"identity audience not ASCII", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{"café"}}}
		}, "services[1].identities[0].audience"},
		{"identity audience too long", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{strings.Repeat("a", 256)}}}
		}, "services[1].identities[0].audience"},
		{"identity ttl too short", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{"x"}, TTLSeconds: 59}}
		}, "services[1].identities[0].ttlSeconds"},
		{"identity ttl negative", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{"x"}, TTLSeconds: -1}}
		}, "services[1].identities[0].ttlSeconds"},
		{"identity ttl too long", func(a *App, d *Deployment) {
			a.Services[1].Identities = []Identity{{Name: "a", Audience: []string{"x"}, TTLSeconds: 86401}}
		}, "services[1].identities[0].ttlSeconds"},
		{"too many identities", func(a *App, d *Deployment) {
			for _, n := range []string{"a", "b", "c", "d", "e"} {
				a.Services[1].Identities = append(a.Services[1].Identities, Identity{Name: n, Audience: []string{"x"}})
			}
		}, "services[1].identities"},

		// DNS.
		{"valid dns", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{
				Servers:  []string{"1.1.1.1", "2606:4700:4700::1111", "10.0.0.2"},
				Searches: []string{"corp.example.com", "a", "xn--bcher-kva.example"},
				Options:  []string{"ndots:2", "edns0", "timeout:3", "rotate", "single-request-reopen"},
			}
		}, ""},
		{"valid dns, only options", func(a *App, d *Deployment) { a.Services[0].DNS = &DNS{Options: []string{"ndots:1"}} }, ""},
		{"dns empty", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{} }, "services[1].dns"},
		{"dns server a name", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Servers: []string{"1.1.1.1", "dns.example.com"}}
		}, "services[1].dns.servers[1]"},
		{"dns server with a zone", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Servers: []string{"fe80::1%eth0"}}
		}, "services[1].dns.servers[0]"},
		{"dns server empty", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Servers: []string{""}} }, "services[1].dns.servers[0]"},
		{"dns server twice", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Servers: []string{"1.1.1.1", "1.1.1.1"}}
		}, "services[1].dns.servers[1]"},
		{"dns four servers", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Servers: []string{"1.1.1.1", "1.0.0.1", "8.8.8.8", "8.8.4.4"}}
		}, "services[1].dns.servers"},
		{"dns search uppercase", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Searches: []string{"Corp.example"}} }, "services[1].dns.searches[0]"},
		{"dns search trailing dot", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Searches: []string{"corp.example."}} }, "services[1].dns.searches[0]"},
		{"dns search label with a leading dash", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Searches: []string{"ok.example", "-bad.example"}}
		}, "services[1].dns.searches[1]"},
		{"dns search label with a trailing dash", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Searches: []string{"bad-.example"}} }, "services[1].dns.searches[0]"},
		{"dns search empty label", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Searches: []string{"a..b"}} }, "services[1].dns.searches[0]"},
		{"dns search label too long", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Searches: []string{strings.Repeat("a", 64) + ".example"}}
		}, "services[1].dns.searches[0]"},
		{"dns search name too long", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Searches: []string{strings.Repeat(strings.Repeat("a", 60)+".", 5) + "com"}}
		}, "services[1].dns.searches[0]"},
		{"dns search twice", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Searches: []string{"a.example", "a.example"}} }, "services[1].dns.searches[1]"},
		{"dns seven searches", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Searches: []string{"a", "b", "c", "d", "e", "f", "g"}}
		}, "services[1].dns.searches"},
		{"dns option with a space", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Options: []string{"ndots: 2"}} }, "services[1].dns.options[0]"},
		{"dns option starting with a digit", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Options: []string{"1ndots"}} }, "services[1].dns.options[0]"},
		{"dns option with a long number", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Options: []string{"ndots:12345"}} }, "services[1].dns.options[0]"},
		{"dns option uppercase", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Options: []string{"EDNS0"}} }, "services[1].dns.options[0]"},
		{"dns option twice", func(a *App, d *Deployment) { a.Services[1].DNS = &DNS{Options: []string{"edns0", "edns0"}} }, "services[1].dns.options[1]"},
		{"dns nine options", func(a *App, d *Deployment) {
			a.Services[1].DNS = &DNS{Options: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}}
		}, "services[1].dns.options"},

		// Ulimits and sysctls (feature 060).
		{"valid ulimits", func(a *App, d *Deployment) {
			a.Services[1].Ulimits = map[string]Ulimit{"memlock": {Soft: -1, Hard: -1}, "nofile": {Soft: 65536, Hard: 65536}}
		}, ""},
		{"valid ulimit, soft below hard", func(a *App, d *Deployment) {
			a.Services[1].Ulimits = map[string]Ulimit{"nofile": {Soft: 1024, Hard: 1048576}, "memlock": {Soft: 0, Hard: 1 << 30}}
		}, ""},
		{"valid memlock, soft below unlimited", func(a *App, d *Deployment) {
			a.Services[1].Ulimits = map[string]Ulimit{"memlock": {Soft: 65536, Hard: -1}}
		}, ""},
		{"ulimit nproc", func(a *App, d *Deployment) { a.Services[1].Ulimits = map[string]Ulimit{"nproc": {Soft: 1, Hard: 1}} }, "services[1].ulimits.nproc"},
		{"ulimit core", func(a *App, d *Deployment) { a.Services[1].Ulimits = map[string]Ulimit{"core": {Soft: 0, Hard: 0}} }, "services[1].ulimits.core"},
		{"ulimit nofile zero", func(a *App, d *Deployment) { a.Services[1].Ulimits = map[string]Ulimit{"nofile": {Soft: 0, Hard: 10}} }, "services[1].ulimits.nofile.soft"},
		{"ulimit nofile unlimited", func(a *App, d *Deployment) { a.Services[1].Ulimits = map[string]Ulimit{"nofile": {Soft: 10, Hard: -1}} }, "services[1].ulimits.nofile.hard"},
		{"ulimit nofile too high", func(a *App, d *Deployment) {
			a.Services[1].Ulimits = map[string]Ulimit{"nofile": {Soft: 1048576, Hard: 1048577}}
		}, "services[1].ulimits.nofile.hard"},
		{"ulimit nofile soft above hard", func(a *App, d *Deployment) {
			a.Services[1].Ulimits = map[string]Ulimit{"nofile": {Soft: 2000, Hard: 1000}}
		}, "services[1].ulimits.nofile.soft"},
		{"ulimit memlock below -1", func(a *App, d *Deployment) {
			a.Services[1].Ulimits = map[string]Ulimit{"memlock": {Soft: -2, Hard: -1}}
		}, "services[1].ulimits.memlock.soft"},
		{"ulimit memlock unlimited soft, limited hard", func(a *App, d *Deployment) {
			a.Services[1].Ulimits = map[string]Ulimit{"memlock": {Soft: -1, Hard: 1000}}
		}, "services[1].ulimits.memlock.soft"},
		{"valid sysctls", func(a *App, d *Deployment) {
			a.Services[1].Sysctls = map[string]string{"net.ipv4.tcp_keepalive_time": "600", "net.core.somaxconn": "1024", "net.ipv4.conf.all.rp-filter": "0"}
		}, ""},
		{"sysctl vm", func(a *App, d *Deployment) { a.Services[1].Sysctls = map[string]string{"vm.max_map_count": "262144"} }, "services[1].sysctls.vm.max_map_count"},
		{"sysctl kernel", func(a *App, d *Deployment) { a.Services[1].Sysctls = map[string]string{"kernel.shmmax": "1"} }, "services[1].sysctls.kernel.shmmax"},
		{"sysctl net, one part", func(a *App, d *Deployment) { a.Services[1].Sysctls = map[string]string{"net.ipv4": "1"} }, "services[1].sysctls.net.ipv4"},
		{"sysctl net, uppercase", func(a *App, d *Deployment) { a.Services[1].Sysctls = map[string]string{"net.IPv4.x": "1"} }, "services[1].sysctls.net.IPv4.x"},
		{"sysctl empty value", func(a *App, d *Deployment) { a.Services[1].Sysctls = map[string]string{"net.core.somaxconn": ""} }, "services[1].sysctls.net.core.somaxconn"},
		{"sysctl value with a space at its end", func(a *App, d *Deployment) {
			a.Services[1].Sysctls = map[string]string{"net.core.somaxconn": "1 "}
		}, "services[1].sysctls.net.core.somaxconn"},
		{"sysctl value with a newline", func(a *App, d *Deployment) {
			a.Services[1].Sysctls = map[string]string{"net.core.somaxconn": "1\n2"}
		}, "services[1].sysctls.net.core.somaxconn"},
		{"sysctl value too long", func(a *App, d *Deployment) {
			a.Services[1].Sysctls = map[string]string{"net.core.somaxconn": strings.Repeat("1", 65)}
		}, "services[1].sysctls.net.core.somaxconn"},
		{"valid sysctl value with inner spaces", func(a *App, d *Deployment) {
			a.Services[1].Sysctls = map[string]string{"net.ipv4.ip_local_port_range": "32768 60999"}
		}, ""},
		{"seventeen sysctls", func(a *App, d *Deployment) {
			a.Services[1].Sysctls = map[string]string{}
			for i := 0; i < 17; i++ {
				a.Services[1].Sysctls[fmt.Sprintf("net.core.x%d", i)] = "1"
			}
		}, "services[1].sysctls"},

		// Files (feature 060).
		{"valid files", func(a *App, d *Deployment) {
			a.Services[1].Secrets = []Secret{{Name: "TLS_KEY"}}
			a.Services[1].Files = []File{
				{Path: "/usr/share/opensearch/config/opensearch.yml", Content: "cluster.name: x\n", Mode: "0640", UID: new(1000), GID: new(0)},
				{Path: "/certs/node.key", Secret: "TLS_KEY", Mode: "400"},
				{Path: "/certs/node2.key", Secret: "TLS_KEY"},
			}
		}, ""},
		{"valid file inside a volume", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Files = []File{{Path: "/data/conf/app.yml", Content: "a: 1"}}
		}, ""},
		{"file path relative", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "etc/app.yml", Content: "a"}} }, "services[1].files[0].path"},
		{"file path empty", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Content: "a"}} }, "services[1].files[0].path"},
		{"file path root", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/", Content: "a"}} }, "services[1].files[0].path"},
		{"file path unclean", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/etc/../app.yml", Content: "a"}} }, "services[1].files[0].path"},
		{"file path trailing slash", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/etc/app/", Content: "a"}} }, "services[1].files[0].path"},
		{"file path with a space", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/etc/my app.yml", Content: "a"}} }, "services[1].files[0].path"},
		{"file path in proc", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/proc/x", Content: "a"}} }, "services[1].files[0].path"},
		{"file path in secrets", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/secrets/x", Content: "a"}} }, "services[1].files[0].path"},
		{"file path hosts", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/etc/hosts", Content: "a"}} }, "services[1].files[0].path"},
		{"file path a volume's mount", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Files = []File{{Path: "/data", Content: "a"}}
		}, "services[1].files[0].path"},
		{"file inside an earlier file", func(a *App, d *Deployment) {
			a.Services[1].Files = []File{{Path: "/etc/app", Content: "a"}, {Path: "/etc/app/x.conf", Content: "b"}}
		}, "services[1].files[1].path"},
		{"file that is a folder of an earlier file", func(a *App, d *Deployment) {
			a.Services[1].Files = []File{{Path: "/etc/app/x.conf", Content: "b"}, {Path: "/etc/app", Content: "a"}}
		}, "services[1].files[1].path"},
		{"file inside a later-listed file, three files", func(a *App, d *Deployment) {
			a.Services[1].Files = []File{{Path: "/a", Content: "a"}, {Path: "/b/c", Content: "b"}, {Path: "/b/c/d", Content: "c"}}
		}, "services[1].files[2].path"},
		{"valid files that share only a prefix of letters", func(a *App, d *Deployment) {
			a.Services[1].Files = []File{{Path: "/etc/app", Content: "a"}, {Path: "/etc/app2", Content: "b"}, {Path: "/etc/application/x.conf", Content: "c"}}
		}, ""},
		{"file path twice", func(a *App, d *Deployment) {
			a.Services[1].Files = []File{{Path: "/a", Content: "a"}, {Path: "/a", Content: "b"}}
		}, "services[1].files[1].path"},
		{"file with neither", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/a"}} }, "services[1].files[0]"},
		{"file with both", func(a *App, d *Deployment) {
			a.Services[1].Secrets = []Secret{{Name: "K"}}
			a.Services[1].Files = []File{{Path: "/a", Content: "x", Secret: "K"}}
		}, "services[1].files[0]"},
		{"file secret not the service's", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "K"}}
			a.Services[1].Files = []File{{Path: "/a", Secret: "K"}}
		}, "services[1].files[0].secret"},
		{"file content with NUL", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/a", Content: "a\x00b"}} }, "services[1].files[0].content"},
		{"file content not UTF-8", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/a", Content: "a\xffb"}} }, "services[1].files[0].content"},
		{"file content too large", func(a *App, d *Deployment) {
			a.Services[1].Files = []File{{Path: "/a", Content: strings.Repeat("x", 64<<10+1)}}
		}, "services[1].files[0].content"},
		{"files too large together", func(a *App, d *Deployment) {
			for i := 0; i < 5; i++ {
				a.Services[1].Files = append(a.Services[1].Files, File{Path: fmt.Sprintf("/f%d", i), Content: strings.Repeat("x", 60<<10)})
			}
		}, "services[1].files[4].content"},
		{"files too large across services", func(a *App, d *Deployment) {
			for i := 0; i < 4; i++ {
				a.Services[0].Files = append(a.Services[0].Files, File{Path: fmt.Sprintf("/f%d", i), Content: strings.Repeat("x", 60<<10)})
			}
			a.Services[1].Files = []File{{Path: "/g", Content: strings.Repeat("x", 60<<10)}}
		}, "services[1].files[0].content"},
		{"file mode a word", func(a *App, d *Deployment) {
			a.Services[1].Files = []File{{Path: "/a", Content: "a", Mode: "rw-r--r--"}}
		}, "services[1].files[0].mode"},
		{"file mode 8", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/a", Content: "a", Mode: "0680"}} }, "services[1].files[0].mode"},
		{"file mode too long", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/a", Content: "a", Mode: "00644"}} }, "services[1].files[0].mode"},
		{"file uid negative", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/a", Content: "a", UID: new(-1)}} }, "services[1].files[0].uid"},
		{"file gid too large", func(a *App, d *Deployment) { a.Services[1].Files = []File{{Path: "/a", Content: "a", GID: new(65536)}} }, "services[1].files[0].gid"},
		{"seventeen files", func(a *App, d *Deployment) {
			for i := 0; i < 17; i++ {
				a.Services[1].Files = append(a.Services[1].Files, File{Path: fmt.Sprintf("/f%d", i), Content: "a"})
			}
		}, "services[1].files"},

		// Env.
		{"env name empty", func(a *App, d *Deployment) { a.Services[0].Env = []EnvVar{{Name: "", Value: "x"}} }, "services[0].env[0].name"},
		{"env name with =", func(a *App, d *Deployment) { a.Services[0].Env = []EnvVar{{Name: "A=B"}} }, "services[0].env[0].name"},
		{"env name with NUL", func(a *App, d *Deployment) { a.Services[0].Env = []EnvVar{{Name: "A\x00"}} }, "services[0].env[0].name"},
		{"env name duplicate", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "A", Value: "1"}, {Name: "A", Value: "2"}}
		}, "services[0].env[1].name"},

		// Secrets.
		{"valid secrets, kept and set", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "DATABASE_URL"}, {Name: "_api_key2", Value: new("line\n\"q\" $X {{y}} é")}}
		}, ""},
		{"valid empty secret value", func(a *App, d *Deployment) { a.Services[0].Secrets = []Secret{{Name: "A", Value: new("")}} }, ""},
		{"valid same secret name in two services", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A"}}
			a.Services[1].Secrets = []Secret{{Name: "A"}}
		}, ""},
		{"secret name empty", func(a *App, d *Deployment) { a.Services[0].Secrets = []Secret{{Name: ""}} }, "services[0].secrets[0].name"},
		{"secret name starts with a digit", func(a *App, d *Deployment) { a.Services[0].Secrets = []Secret{{Name: "1A"}} }, "services[0].secrets[0].name"},
		{"secret name with a dot", func(a *App, d *Deployment) { a.Services[1].Secrets = []Secret{{Name: "A.B"}} }, "services[1].secrets[0].name"},
		{"secret name duplicate", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A"}, {Name: "A", Value: new("x")}}
		}, "services[0].secrets[1].name"},
		{"secret name also in env", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "PORT", Value: "80"}}
			a.Services[0].Secrets = []Secret{{Name: "PORT", Value: new("x")}}
		}, "services[0].secrets[0].name"},
		{"secret value with NUL", func(a *App, d *Deployment) { a.Services[0].Secrets = []Secret{{Name: "A", Value: new("a\x00b")}} }, "services[0].secrets[0].value"},
		{"secret value not UTF-8", func(a *App, d *Deployment) { a.Services[0].Secrets = []Secret{{Name: "A", Value: new("\xff")}} }, "services[0].secrets[0].value"},

		// Secret references (feature 037).
		{"valid reference", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "bella-prod", Path: "DATABASE_URL"}}}
		}, ""},
		{"reference with a value", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Value: new("x"), From: &SecretRef{Provider: "bella", Path: "A"}}}
		}, "services[0].secrets[0].from"},
		{"reference provider uppercase", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "Bella", Path: "A"}}}
		}, "services[0].secrets[0].from.provider"},
		{"reference provider empty", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Path: "A"}}}
		}, "services[0].secrets[0].from.provider"},
		{"reference provider with --", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "a--b", Path: "A"}}}
		}, "services[0].secrets[0].from.provider"},
		{"reference path empty", func(a *App, d *Deployment) {
			a.Services[1].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "bella"}}}
		}, "services[1].secrets[0].from.path"},
		{"reference path too long", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "bella", Path: strings.Repeat("a", 513)}}}
		}, "services[0].secrets[0].from.path"},
		{"reference path at the limit", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "bella", Path: strings.Repeat("a", 512)}}}
		}, ""},
		{"reference path with a control character", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "bella", Path: "a\nb"}}}
		}, "services[0].secrets[0].from.path"},
		{"reference path not UTF-8", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "bella", Path: "\xff"}}}
		}, "services[0].secrets[0].from.path"},

		// Secret templates (feature 053).
		{"valid template", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "Host=db;Password=${pw}$$", Refs: map[string]SecretRef{"pw": {Provider: "bella", Path: "DB"}}}}
		}, ""},
		{"valid template with two refs", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "${u}:${p}", Refs: map[string]SecretRef{"u": {Provider: "bella", Path: "U"}, "p": {Provider: "bella", Path: "P"}}}}
		}, ""},
		{"template with a value", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Value: new("x"), Template: "${a}", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "A"}}}}
		}, "services[0].secrets[0].template"},
		{"template with a from", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", From: &SecretRef{Provider: "bella", Path: "A"}, Template: "${a}", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "A"}}}}
		}, "services[0].secrets[0].template"},
		{"refs without a template", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "A"}}}}
		}, "services[0].secrets[0].refs"},
		{"template using a ref it doesn't have", func(a *App, d *Deployment) {
			a.Services[1].Secrets = []Secret{{Name: "A", Template: "x${a}"}}
		}, "services[1].secrets[0].template"},
		{"template with no reference", func(a *App, d *Deployment) {
			a.Services[1].Secrets = []Secret{{Name: "A", Template: "plain"}}
		}, "services[1].secrets[0].refs"},
		{"template with a lone dollar", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "p$w"}}
		}, "services[0].secrets[0].template"},
		{"template names an unknown ref", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "${b}", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "A"}}}}
		}, "services[0].secrets[0].template"},
		{"ref not used", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "${a}", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "A"}, "b": {Provider: "bella", Path: "B"}}}}
		}, "services[0].secrets[0].refs.b"},
		{"ref name invalid", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "x", Refs: map[string]SecretRef{"1a": {Provider: "bella", Path: "A"}}}}
		}, "services[0].secrets[0].refs.1a"},
		{"ref provider uppercase", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "${a}", Refs: map[string]SecretRef{"a": {Provider: "Bella", Path: "A"}}}}
		}, "services[0].secrets[0].refs.a.provider"},
		{"ref path empty", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "${a}", Refs: map[string]SecretRef{"a": {Provider: "bella"}}}}
		}, "services[0].secrets[0].refs.a.path"},
		{"ref path with a control character", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "${a}", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "a\nb"}}}}
		}, "services[0].secrets[0].refs.a.path"},
		{"template too long", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: strings.Repeat("a", 4097)}}
		}, "services[0].secrets[0].template"},
		{"template one byte over the limit", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: strings.Repeat("a", 4093) + "${a}", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "A"}}}}
		}, "services[0].secrets[0].template"},
		{"template at the limit", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: strings.Repeat("a", 4092) + "${a}", Refs: map[string]SecretRef{"a": {Provider: "bella", Path: "A"}}}}
		}, ""},
		{"template not UTF-8", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "\xff"}}
		}, "services[0].secrets[0].template"},
		{"template with a NUL", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "A", Template: "a\x00b"}}
		}, "services[0].secrets[0].template"},
		{"too many refs", func(a *App, d *Deployment) { a.Services[0].Secrets = []Secret{manyRefs(17)} }, "services[0].secrets[0].refs"},
		{"sixteen refs", func(a *App, d *Deployment) { a.Services[0].Secrets = []Secret{manyRefs(16)} }, ""},

		// Source kinds and volumes.
		{"valid compose source", func(a *App, d *Deployment) { a.Source.Kind = SourceCompose }, ""},
		{"unknown source", func(a *App, d *Deployment) { a.Source.Kind = "git" }, "source.kind"},
		{"valid volumes", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "db_data-1", Path: "/var/lib/data"}, {Name: "cache", Path: "/cache", ReadOnly: true}}
		}, ""},
		{"volume name uppercase", func(a *App, d *Deployment) { a.Services[1].Volumes = []Volume{{Name: "Data", Path: "/d"}} }, "services[1].volumes[0].name"},
		{"volume name with a dot", func(a *App, d *Deployment) { a.Services[1].Volumes = []Volume{{Name: "a.b", Path: "/d"}} }, "services[1].volumes[0].name"},
		{"volume name with Caravana's prefix", func(a *App, d *Deployment) { a.Services[1].Volumes = []Volume{{Name: "caravana-build", Path: "/d"}} }, "services[1].volumes[0].name"},
		{"volume path relative", func(a *App, d *Deployment) { a.Services[1].Volumes = []Volume{{Name: "d", Path: "data"}} }, "services[1].volumes[0].path"},
		{"volume path root", func(a *App, d *Deployment) { a.Services[1].Volumes = []Volume{{Name: "d", Path: "/"}} }, "services[1].volumes[0].path"},
		{"volume path not clean", func(a *App, d *Deployment) { a.Services[1].Volumes = []Volume{{Name: "d", Path: "/a/../b"}} }, "services[1].volumes[0].path"},
		{"volume path twice", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "a", Path: "/d"}, {Name: "b", Path: "/d"}}
		}, "services[1].volumes[1].path"},
		{"volume in two services", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "shared", Path: "/d"}}
			a.Services[1].Volumes = []Volume{{Name: "shared", Path: "/d"}}
		}, "services[1].volumes[0].name"},
		{"volume with two copies", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "d", Path: "/d"}}
			a.Services[1].Replicas = new(2)
		}, "services[1].replicas"},

		// Backups (web has a port; the worker has none).
		{"valid backup with a password in env", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, Schedule: "*/15 * * * *", Keep: 3}
		}, ""},
		{"valid backup with a password secret", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "POSTGRES_PASSWORD"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres}
		}, ""},
		{"backup engine redis", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: "redis"}
		}, "services[0].backup.engine"},

		// The mysql and mongodb dump engines (feature 046): port and login by name.
		{"valid mysql backup with a root password", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MARIADB_ROOT_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL, Schedule: "*/15 * * * *", Keep: 3}
		}, ""},
		{"valid mysql backup with MYSQL_ROOT_PASSWORD as a secret", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "MYSQL_ROOT_PASSWORD"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL}
		}, ""},
		{"valid mysql backup with a user and password", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MYSQL_USER", Value: "app"}}
			a.Services[0].Secrets = []Secret{{Name: "MYSQL_PASSWORD"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL}
		}, ""},
		{"mysql backup with a user and no password", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MYSQL_USER", Value: "app"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL}
		}, "services[0].backup"},
		{"mysql backup with a password and no user", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MARIADB_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL}
		}, "services[0].backup"},
		{"mysql backup with only a postgres password", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL}
		}, "services[0].backup"},
		{"mysql backup without ports", func(a *App, d *Deployment) {
			a.Services[1].Env = []EnvVar{{Name: "MYSQL_ROOT_PASSWORD", Value: "pw"}}
			a.Services[1].Backup = &Backup{Engine: BackupMySQL}
		}, "services[1].backup"},
		{"mysql backup keep too many", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MYSQL_ROOT_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL, Keep: 101}
		}, "services[0].backup.keep"},
		{"mysql backup naming a file", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MYSQL_ROOT_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupMySQL, File: "/data/x.db"}
		}, "services[0].backup.file"},
		{"valid mongodb backup", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MONGO_INITDB_ROOT_USERNAME", Value: "root"}}
			a.Services[0].Secrets = []Secret{{Name: "MONGO_INITDB_ROOT_PASSWORD"}}
			a.Services[0].Backup = &Backup{Engine: BackupMongoDB, Schedule: BackupScheduleNever}
		}, ""},
		{"mongodb backup without a user", func(a *App, d *Deployment) {
			a.Services[0].Secrets = []Secret{{Name: "MONGO_INITDB_ROOT_PASSWORD"}}
			a.Services[0].Backup = &Backup{Engine: BackupMongoDB}
		}, "services[0].backup"},
		{"mongodb backup without a password", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MONGO_INITDB_ROOT_USERNAME", Value: "root"}}
			a.Services[0].Backup = &Backup{Engine: BackupMongoDB}
		}, "services[0].backup"},
		{"mongodb backup without ports", func(a *App, d *Deployment) {
			a.Services[1].Env = []EnvVar{{Name: "MONGO_INITDB_ROOT_USERNAME", Value: "root"}, {Name: "MONGO_INITDB_ROOT_PASSWORD", Value: "pw"}}
			a.Services[1].Backup = &Backup{Engine: BackupMongoDB}
		}, "services[1].backup"},
		{"mongodb backup with a restore schedule", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "MONGO_INITDB_ROOT_USERNAME", Value: "root"}, {Name: "MONGO_INITDB_ROOT_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupMongoDB, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: "golden"}}
		}, ""},
		{"backup keep too many", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, Keep: 101}
		}, "services[0].backup.keep"},
		{"backup schedule not cron", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, Schedule: "daily"}
		}, "services[0].backup.schedule"},
		{"backup without ports", func(a *App, d *Deployment) {
			a.Services[1].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[1].Backup = &Backup{Engine: BackupPostgres}
		}, "services[1].backup"},
		{"backup without a password", func(a *App, d *Deployment) { a.Services[0].Backup = &Backup{Engine: BackupPostgres} }, "services[0].backup"},
		{"postgres backup with a volume", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Volumes = []Volume{{Name: "pgdata", Path: "/var/lib/postgresql/data"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres}
		}, ""},

		// Volume backups need a volume, and no ports or password (the worker has none).
		{"valid volume backup", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Schedule: "*/15 * * * *", Keep: 3}
		}, ""},
		{"valid volume backup with ports and a read-only volume", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "data", Path: "/data", ReadOnly: true}}
			a.Services[0].Backup = &Backup{Engine: BackupVolume}
		}, ""},
		{"volume backup without a volume", func(a *App, d *Deployment) {
			a.Services[1].Backup = &Backup{Engine: BackupVolume}
		}, "services[1].backup.engine"},
		{"volume backup keep too many", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Keep: 101}
		}, "services[1].backup.keep"},
		{"volume backup schedule not five fields", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Schedule: "daily"}
		}, "services[1].backup.schedule"},
		{"volume backup schedule out of range", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Schedule: "99 * * * *"}
		}, "services[1].backup.schedule"},
		{"volume backup of a volume shared with another service", func(a *App, d *Deployment) {
			// Refused as a shared volume before the backup is looked at: the
			// model gives every volume to one service, so a backup never shares.
			a.Services[0].Volumes = []Volume{{Name: "shared", Path: "/d"}}
			a.Services[1].Volumes = []Volume{{Name: "shared", Path: "/d"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume}
		}, "services[1].volumes[0].name"},

		// schedule: "never" (feature 039) is for every engine, and only for the backup itself.
		{"postgres backup that never runs by itself", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, Schedule: BackupScheduleNever, Keep: 3}
		}, ""},
		{"volume backup that never runs by itself", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Schedule: BackupScheduleNever, Keep: 3,
				Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: "golden"}}
		}, ""},
		{"sqlite backup that never runs by itself", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db", Schedule: BackupScheduleNever}
		}, ""},
		{"never in capitals is not never", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Schedule: "Never"}
		}, "services[1].backup.schedule"},
		{"restore schedule never", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Schedule: BackupScheduleNever,
				Restore: &RestoreSchedule{Schedule: BackupScheduleNever, From: "golden"}}
		}, "services[1].backup.restore.schedule"},

		// Restore schedules (feature 036) are checked for every engine.
		{"valid volume backup with a restore schedule", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: "golden"}}
		}, ""},
		{"valid sqlite backup with a restore schedule", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db", Restore: &RestoreSchedule{Schedule: "*/30 * * * *", From: "demo-1"}}
		}, ""},
		{"valid postgres backup with a restore schedule", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: "g"}}
		}, ""},
		{"restore label of the longest length", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: strings.Repeat("a", 32)}}
		}, ""},
		{"restore without a schedule", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{From: "golden"}}
		}, "services[1].backup.restore.schedule"},
		{"restore without a label", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 4 * * *"}}
		}, "services[1].backup.restore.from"},
		{"restore schedule with six fields", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 0 4 * * *", From: "golden"}}
		}, "services[1].backup.restore.schedule"},
		{"restore schedule out of range", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db", Restore: &RestoreSchedule{Schedule: "99 * * * *", From: "golden"}}
		}, "services[1].backup.restore.schedule"},
		{"restore schedule not cron on postgres", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, Restore: &RestoreSchedule{Schedule: "nightly", From: "golden"}}
		}, "services[0].backup.restore.schedule"},
		{"restore label in upper case", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: "Golden"}}
		}, "services[1].backup.restore.from"},
		{"restore label with a space", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: "my golden"}}
		}, "services[1].backup.restore.from"},
		{"restore label starting with a hyphen", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: "-golden"}}
		}, "services[1].backup.restore.from"},
		{"restore label too long", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Restore: &RestoreSchedule{Schedule: "0 4 * * *", From: strings.Repeat("a", 33)}}
		}, "services[1].backup.restore.from"},

		// Where backups go (feature 052).
		{"valid destination and copies", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Destination: "main", CopyTo: []string{"offsite", "client-a"}, CopyKeep: 14}
		}, ""},
		{"valid copy without a destination named", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, CopyTo: []string{"offsite"}}
		}, ""},
		{"destination not a label", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Destination: "Main"}
		}, "services[1].backup.destination"},
		{"copy not a label", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, CopyTo: []string{"offsite", "-x"}}
		}, "services[1].backup.copyTo[1]"},
		{"three copies", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, CopyTo: []string{"a", "b", "c"}}
		}, "services[1].backup.copyTo"},
		{"copy listed twice", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, CopyTo: []string{"a", "a"}}
		}, "services[1].backup.copyTo[1]"},
		{"copy equal to the destination", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Destination: "main", CopyTo: []string{"main"}}
		}, "services[1].backup.copyTo[0]"},
		{"copy keep without copies", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, CopyKeep: 5}
		}, "services[1].backup.copyKeep"},
		{"copy keep too many", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, CopyTo: []string{"a"}, CopyKeep: 101}
		}, "services[1].backup.copyKeep"},
		{"negative copy keep", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, CopyTo: []string{"a"}, CopyKeep: -1}
		}, "services[1].backup.copyKeep"},
		{"destination on a postgres backup", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, Destination: "client-a", CopyTo: []string{"offsite"}}
		}, ""},

		// SQLite backups: the file lies inside a writable volume of the service.
		{"valid sqlite backup", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db", Schedule: "*/15 * * * *", Keep: 3}
		}, ""},
		{"valid sqlite backup in a subdirectory with ports", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[0].Backup = &Backup{Engine: BackupSQLite, File: "/data/db/my-app_1@2+3.sqlite3"}
		}, ""},
		{"valid sqlite backup in a nested writable volume", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data", ReadOnly: true}, {Name: "db", Path: "/data/db"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/db/app.db"}
		}, ""},
		{"sqlite backup without a volume", func(a *App, d *Deployment) {
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db"}
		}, "services[1].backup.engine"},
		{"sqlite backup without a file", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite}
		}, "services[1].backup.file"},
		{"sqlite backup file too long", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/" + strings.Repeat("a", 1024)}
		}, "services[1].backup.file"},
		{"sqlite backup file relative", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "data/app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file not clean", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/x/../app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file with a space", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/my app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file with a quote", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/a'b.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file with a newline", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/a\nb.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file is the mount", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data"}
		}, "services[1].backup.file"},
		{"sqlite backup file outside every volume", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/other/app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file beside a volume's name", func(a *App, d *Deployment) {
			// /database is not inside /data: the prefix must end at a "/".
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/database/app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file on a read-only volume", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data", ReadOnly: true}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file on a read-only nested volume", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}, {Name: "ro", Path: "/data/ro", ReadOnly: true}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/ro/app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup file is a wal file", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db-wal"}
		}, "services[1].backup.file"},
		{"sqlite backup file is a shm file", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db-shm"}
		}, "services[1].backup.file"},
		{"sqlite backup file is a journal file", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db-journal"}
		}, "services[1].backup.file"},
		{"sqlite backup file under the restore directory", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/.caravana-restore/app.db"}
		}, "services[1].backup.file"},
		{"sqlite backup keep too many", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db", Keep: 101}
		}, "services[1].backup.keep"},
		{"sqlite backup schedule not five fields", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db", Schedule: "daily"}
		}, "services[1].backup.schedule"},
		{"sqlite backup schedule out of range", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupSQLite, File: "/data/app.db", Schedule: "99 * * * *"}
		}, "services[1].backup.schedule"},
		{"file with the volume engine", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, File: "/data/app.db"}
		}, "services[1].backup.file"},
		{"file with the postgres engine", func(a *App, d *Deployment) {
			a.Services[0].Env = []EnvVar{{Name: "POSTGRES_PASSWORD", Value: "pw"}}
			a.Services[0].Backup = &Backup{Engine: BackupPostgres, File: "/data/app.db"}
		}, "services[0].backup.file"},

		// OpenSearch backups (feature 061): the repository is a writable volume or a folder in one.
		{"valid opensearch backup in a folder", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/usr/share/opensearch/data"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/usr/share/opensearch/data/snaps", Schedule: "0 2 * * *"}
		}, ""},
		{"valid opensearch backup on the mount itself and no login", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots"}
		}, ""},
		{"opensearch backup without a port", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[1].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots"}
		}, "services[1].backup"},
		{"opensearch backup without a volume", func(a *App, d *Deployment) {
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots"}
		}, "services[0].backup.engine"},
		{"opensearch backup without a repository", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch}
		}, "services[0].backup.repository"},
		{"opensearch repository relative", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "snapshots"}
		}, "services[0].backup.repository"},
		{"opensearch repository not clean", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots/../snapshots"}
		}, "services[0].backup.repository"},
		{"opensearch repository with a quote", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots/a'b"}
		}, "services[0].backup.repository"},
		{"opensearch repository too long", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots/" + strings.Repeat("a", 1024)}
		}, "services[0].backup.repository"},
		{"opensearch repository outside every volume", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/other"}
		}, "services[0].backup.repository"},
		{"opensearch repository beside a volume's name", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snap"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots"}
		}, "services[0].backup.repository"},
		{"opensearch repository on a read-only volume", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots", ReadOnly: true}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots/x"}
		}, "services[0].backup.repository"},
		{"opensearch repository under the restore directory", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots/.caravana-restore"}
		}, "services[0].backup.repository"},
		{"opensearch schedule out of range", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots", Schedule: "99 * * * *"}
		}, "services[0].backup.schedule"},
		{"repository with the volume engine", func(a *App, d *Deployment) {
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: BackupVolume, Repository: "/data"}
		}, "services[1].backup.repository"},
		{"file with the opensearch engine", func(a *App, d *Deployment) {
			a.Services[0].Volumes = []Volume{{Name: "snapshots", Path: "/snapshots"}}
			a.Services[0].Backup = &Backup{Engine: BackupOpenSearch, Repository: "/snapshots", File: "/snapshots/x.db"}
		}, "services[0].backup.file"},

		// The tasks Caravana adds beside a service with a sqlite backup own their names.
		{"reserved sqlite task name", func(a *App, d *Deployment) {
			a.Services[1].Name = SQLiteTaskName
			delete(d.Digests, "worker")
			d.Digests[SQLiteTaskName] = testDigest
		}, "services[1].name"},
		{"reserved upload task name", func(a *App, d *Deployment) {
			a.Services[1].Name = UploadTaskName
			delete(d.Digests, "worker")
			d.Digests[UploadTaskName] = testDigest
		}, "services[1].name"},

		// The task Caravana adds beside a service with a volume owns its name.
		{"reserved service name", func(a *App, d *Deployment) {
			a.Services[1].Name = ReservedServiceName
			delete(d.Digests, "worker")
			d.Digests[ReservedServiceName] = testDigest
		}, "services[1].name"},

		// Nomad shares the folder "alloc" between a copy's tasks and refuses a task of that name.
		{"service named alloc", func(a *App, d *Deployment) {
			a.Services[1].Name = AllocFolderName
			delete(d.Digests, "worker")
			d.Digests[AllocFolderName] = testDigest
		}, "services[1].name"},
		{"service named secrets", func(a *App, d *Deployment) {
			a.Services[1].Name = "secrets"
			delete(d.Digests, "worker")
			d.Digests["secrets"] = testDigest
		}, ""},

		// Ports.
		{"port name empty", func(a *App, d *Deployment) { a.Services[0].Ports[0].Name = "" }, "services[0].ports[0].name"},
		{"port name uppercase", func(a *App, d *Deployment) { a.Services[0].Ports[0].Name = "HTTP" }, "services[0].ports[0].name"},
		{"port name hyphen", func(a *App, d *Deployment) { a.Services[0].Ports[0].Name = "my-port" }, "services[0].ports[0].name"},
		{"port name leading digit", func(a *App, d *Deployment) { a.Services[0].Ports[0].Name = "1http" }, "services[0].ports[0].name"},
		{"port name duplicate", func(a *App, d *Deployment) {
			a.Services[0].Ports = append(a.Services[0].Ports, Port{Name: "http", ContainerPort: 8081})
		}, "services[0].ports[1].name"},
		{"container port zero", func(a *App, d *Deployment) { a.Services[0].Ports[0].ContainerPort = 0 }, "services[0].ports[0].containerPort"},
		{"container port too high", func(a *App, d *Deployment) { a.Services[0].Ports[0].ContainerPort = 65536 }, "services[0].ports[0].containerPort"},

		// Published ports (spec 041).
		{"valid published tcp+udp port", func(a *App, d *Deployment) {
			a.Services[1].Ports = []Port{{Name: "turn", ContainerPort: 3478, Protocol: ProtocolTCPUDP, Published: 3478}}
			a.Services[1].Health = &HealthCheck{}
		}, ""},
		{"valid udp port beside a tcp health port", func(a *App, d *Deployment) {
			a.Services[1].Ports = []Port{
				{Name: "http", ContainerPort: 80},
				{Name: "game", ContainerPort: 7777, Protocol: ProtocolUDP, Published: 7777},
			}
			a.Services[1].Health = &HealthCheck{Port: "http"}
		}, ""},
		{"protocol unknown", func(a *App, d *Deployment) { a.Services[0].Ports[0].Protocol = "sctp" }, "services[0].ports[0].protocol"},
		{"protocol uppercase", func(a *App, d *Deployment) { a.Services[0].Ports[0].Protocol = "TCP" }, "services[0].ports[0].protocol"},
		{"published negative", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = -1 }, "services[0].ports[0].published"},
		{"published too high", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = 65536 }, "services[0].ports[0].published"},
		{"published ssh", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = 22 }, "services[0].ports[0].published"},
		{"published http", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = 80 }, "services[0].ports[0].published"},
		{"published https", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = 443 }, "services[0].ports[0].published"},
		{"published nomad rpc", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = 4647 }, "services[0].ports[0].published"},
		{"published caravana", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = 7070 }, "services[0].ports[0].published"},
		{"published wireguard", func(a *App, d *Deployment) { a.Services[0].Ports[0].Published = 51820 }, "services[0].ports[0].published"},
		{"published twice in one service", func(a *App, d *Deployment) {
			a.Services[0].Ports = append(a.Services[0].Ports, Port{Name: "alt", ContainerPort: 9000, Published: 3478})
			a.Services[0].Ports[0].Published = 3478
		}, "services[0].ports[1].published"},
		{"published twice across services", func(a *App, d *Deployment) {
			a.Services[0].Ports[0].Published = 3478
			a.Services[1].Ports = []Port{{Name: "turn", ContainerPort: 3478, Published: 3478}}
			a.Services[1].Health = &HealthCheck{}
		}, "services[1].ports[0].published"},
		{"too many published ports", func(a *App, d *Deployment) {
			a.Services[0].Ports = nil
			for i := 0; i <= MaxPublishedPorts; i++ {
				a.Services[0].Ports = append(a.Services[0].Ports, Port{Name: fmt.Sprintf("p%d", i), ContainerPort: 20000 + i, Published: 20000 + i})
			}
			a.Services[0].Domains = nil
			a.Services[0].Health = &HealthCheck{Port: "p0"}
		}, "services[0].ports"},
		{"published with replicas", func(a *App, d *Deployment) {
			a.Services[0].Ports[0].Published = 3478
			a.Services[0].Replicas = new(2)
		}, "services[0].replicas"},
		{"domain on a udp port", func(a *App, d *Deployment) {
			a.Services[0].Ports[0].Protocol = ProtocolUDP
		}, "services[0].domains[0].port"},
		{"health on a named udp port", func(a *App, d *Deployment) {
			a.Services[0].Ports = append(a.Services[0].Ports, Port{Name: "game", ContainerPort: 7777, Protocol: ProtocolUDP})
			a.Services[0].Health.Port = "game"
		}, "services[0].health.port"},
		{"health on an implied udp port", func(a *App, d *Deployment) {
			a.Services[1].Ports = []Port{{Name: "game", ContainerPort: 7777, Protocol: ProtocolUDP}}
			a.Services[1].Health = &HealthCheck{}
		}, "services[1].health"},

		// Domain hosts.
		{"host empty", func(a *App, d *Deployment) { a.Services[0].Domains[0].Host = "" }, "services[0].domains[0].host"},
		{"host uppercase", func(a *App, d *Deployment) { a.Services[0].Domains[0].Host = "Shop.example.com" }, "services[0].domains[0].host"},
		{"host with space", func(a *App, d *Deployment) { a.Services[0].Domains[0].Host = "a b.com" }, "services[0].domains[0].host"},
		{"host with backtick", func(a *App, d *Deployment) { a.Services[0].Domains[0].Host = "a`b.com" }, "services[0].domains[0].host"},
		{"host wildcard", func(a *App, d *Deployment) { a.Services[0].Domains[0].Host = "*.example.com" }, "services[0].domains[0].host"},
		{"host trailing dot", func(a *App, d *Deployment) { a.Services[0].Domains[0].Host = "example.com." }, "services[0].domains[0].host"},
		{"host label too long", func(a *App, d *Deployment) {
			a.Services[0].Domains[0].Host = strings.Repeat("a", 64) + ".com"
		}, "services[0].domains[0].host"},
		{"host too long", func(a *App, d *Deployment) {
			label := strings.Repeat("a", 63)
			a.Services[0].Domains[0].Host = strings.Join([]string{label, label, label, label}, ".")
		}, "services[0].domains[0].host"},
		{"host duplicate in service", func(a *App, d *Deployment) {
			a.Services[0].Domains = append(a.Services[0].Domains, Domain{Host: "shop.example.com", Port: "http"})
		}, "services[0].domains[1].host"},
		{"host duplicate across services", func(a *App, d *Deployment) {
			a.Services[1].Ports = []Port{{Name: "http", ContainerPort: 8080}}
			a.Services[1].Domains = []Domain{{Host: "shop.example.com", Port: "http"}}
			a.Services[1].Health = &HealthCheck{}
		}, "services[1].domains[0].host"},

		// Domain ports.
		{"domain port empty", func(a *App, d *Deployment) { a.Services[0].Domains[0].Port = "" }, "services[0].domains[0].port"},
		{"domain port undeclared", func(a *App, d *Deployment) { a.Services[0].Domains[0].Port = "nope" }, "services[0].domains[0].port"},
		{"domains on two ports", func(a *App, d *Deployment) {
			a.Services[0].Ports = append(a.Services[0].Ports, Port{Name: "admin", ContainerPort: 9000})
			a.Services[0].Domains = append(a.Services[0].Domains, Domain{Host: "admin.example.com", Port: "admin"})
		}, "services[0].domains[1].port"},
		{"domain on service without ports", func(a *App, d *Deployment) {
			a.Services[1].Domains = []Domain{{Host: "jobs.example.com", Port: "http"}}
		}, "services[1].domains[0].port"},

		// Health check.
		{"health missing with ports", func(a *App, d *Deployment) { a.Services[0].Health = nil }, "services[0].health"},
		{"health on service without ports", func(a *App, d *Deployment) { a.Services[1].Health = &HealthCheck{} }, "services[1].health"},
		{"health path without slash", func(a *App, d *Deployment) { a.Services[0].Health.Path = "healthz" }, "services[0].health.path"},
		{"health port undeclared", func(a *App, d *Deployment) { a.Services[0].Health.Port = "nope" }, "services[0].health.port"},
		{"health port ambiguous", func(a *App, d *Deployment) {
			a.Services[0].Ports = append(a.Services[0].Ports, Port{Name: "metrics", ContainerPort: 9100})
			a.Services[0].Domains = nil
		}, "services[0].health.port"},
		{"health interval negative", func(a *App, d *Deployment) { a.Services[0].Health.Interval = -time.Second }, "services[0].health.interval"},
		{"health timeout negative", func(a *App, d *Deployment) { a.Services[0].Health.Timeout = -time.Second }, "services[0].health.timeout"},
		{"health start period negative", func(a *App, d *Deployment) { a.Services[0].Health.StartPeriod = -time.Minute }, "services[0].health.startPeriod"},
		{"health start period too short", func(a *App, d *Deployment) { a.Services[0].Health.StartPeriod = 29 * time.Second }, "services[0].health.startPeriod"},
		{"health start period too long", func(a *App, d *Deployment) { a.Services[0].Health.StartPeriod = 30*time.Minute + time.Second }, "services[0].health.startPeriod"},

		// Deployment.
		{"deployment id empty", func(a *App, d *Deployment) { d.ID = "" }, "deployment.id"},
		{"trigger empty", func(a *App, d *Deployment) { d.Trigger = "" }, "deployment.trigger"},
		{"trigger unknown", func(a *App, d *Deployment) { d.Trigger = "rollback" }, "deployment.trigger"},
		{"digest missing", func(a *App, d *Deployment) { delete(d.Digests, "web") }, "deployment.digests[web]"},
		{"digests nil", func(a *App, d *Deployment) { d.Digests = nil }, "deployment.digests[web]"},
		{"digest is a tag", func(a *App, d *Deployment) { d.Digests["web"] = "traefik/whoami:latest" }, "deployment.digests[web]"},
		{"digest too short", func(a *App, d *Deployment) { d.Digests["web"] = "traefik/whoami@sha256:abc" }, "deployment.digests[web]"},
		{"digest uppercase hex", func(a *App, d *Deployment) {
			d.Digests["web"] = "traefik/whoami@sha256:" + strings.Repeat("A", 64)
		}, "deployment.digests[web]"},
		{"digest with tag", func(a *App, d *Deployment) { d.Digests["web"] = "ghcr.io/acme/shop:main" + sha }, "deployment.digests[web]"},
		{"digest for unknown service", func(a *App, d *Deployment) { d.Digests["db"] = testDigest }, "deployment.digests[db]"},
		{"extra digests reported sorted", func(a *App, d *Deployment) {
			d.Digests["b"] = testDigest
			d.Digests["a"] = testDigest
		}, "deployment.digests[a]"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Fresh fixtures per case, so one case's mutation can't leak into another.
			a, d := validApp(), validDeployment()
			tc.mutate(&a, &d)

			err := Validate(a, d)

			// ValidateApp reports the same first error for every app-level
			// problem, and none for a deployment problem.
			appErr := ValidateApp(a)
			if strings.HasPrefix(tc.wantField, "deployment.") || tc.wantField == "" {
				if appErr != nil {
					t.Errorf("ValidateApp() = %v, want nil", appErr)
				}
			} else if appErr == nil || appErr.Error() != err.Error() {
				t.Errorf("ValidateApp() = %v, want the same error as Validate: %v", appErr, err)
			}

			if tc.wantField == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}

			var fe *FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Validate() = %v, want a *FieldError for %q", err, tc.wantField)
			}
			if fe.Field != tc.wantField {
				t.Errorf("Field = %q, want %q (error: %v)", fe.Field, tc.wantField, err)
			}
			if fe.Message == "" {
				t.Errorf("Message is empty for %q", fe.Field)
			}
		})
	}
}

func TestSecretErrorsHideValues(t *testing.T) {
	marker := "s3cr3t-marker"
	for _, v := range []string{marker + "\x00", marker + "\xff"} {
		a := validApp()
		a.Services[0].Secrets = []Secret{{Name: "A", Value: new(v)}}
		err := ValidateApp(a)
		if err == nil || strings.Contains(err.Error(), marker) {
			t.Errorf("ValidateApp = %v, want an error without the value", err)
		}
	}
}

func TestWithoutSecretValues(t *testing.T) {
	a := validApp()
	a.Services[0].Secrets = []Secret{{Name: "A", Value: new("one")}, {Name: "B"}}
	got := a.WithoutSecretValues()
	if len(got.Services[0].Secrets) != 2 || got.Services[0].Secrets[0].Name != "A" {
		t.Fatalf("names = %+v, want A and B", got.Services[0].Secrets)
	}
	for _, s := range got.Services[0].Secrets {
		if s.Value != nil {
			t.Errorf("secret %s kept its value", s.Name)
		}
	}
	if v := a.Services[0].Secrets[0].Value; v == nil || *v != "one" {
		t.Error("WithoutSecretValues changed the original app")
	}
}

func TestWithoutSecretValuesKeepsReferences(t *testing.T) {
	a := validApp()
	ref := &SecretRef{Provider: "bella-prod", Path: "DB"}
	a.Services[0].Secrets = []Secret{{Name: "A", Value: new("one")}, {Name: "B", From: ref}}
	got := a.WithoutSecretValues().Services[0].Secrets
	if got[0].Value != nil || got[0].From != nil {
		t.Errorf("typed secret = %+v, want the name only", got[0])
	}
	if got[1].From == nil || *got[1].From != *ref {
		t.Errorf("reference = %+v, want %+v kept", got[1].From, ref)
	}
}

// An app that uses no reference marshals exactly as before 037, so no stored
// app's revision moves.
func TestSecretWithoutReferenceJSONUnchanged(t *testing.T) {
	b, err := json.Marshal([]Secret{{Name: "A"}, {Name: "B", Value: new("v")}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `[{"name":"A"},{"name":"B","value":"v"}]`; got != want {
		t.Errorf("json = %s, want %s", got, want)
	}
	b, err = json.Marshal(Secret{Name: "C", From: &SecretRef{Provider: "bella", Path: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"name":"C","from":{"provider":"bella","path":"C"}}`; got != want {
		t.Errorf("json = %s, want %s", got, want)
	}
}

func TestSQLiteFile(t *testing.T) {
	tests := []struct {
		name       string
		svc        Service
		wantVolume string
		wantInside string
		wantOK     bool
	}{
		{"no backup", Service{Volumes: []Volume{{Name: "data", Path: "/data"}}}, "", "", false},
		{"another engine", Service{
			Volumes: []Volume{{Name: "data", Path: "/data"}},
			Backup:  &Backup{Engine: BackupVolume, File: "/data/app.db"},
		}, "", "", false},
		{"in the volume", Service{
			Volumes: []Volume{{Name: "data", Path: "/data"}},
			Backup:  &Backup{Engine: BackupSQLite, File: "/data/app.db"},
		}, "data", "app.db", true},
		{"in a subdirectory", Service{
			Volumes: []Volume{{Name: "data", Path: "/data"}},
			Backup:  &Backup{Engine: BackupSQLite, File: "/data/db/app.db"},
		}, "data", "db/app.db", true},
		{"the longest volume wins", Service{
			Volumes: []Volume{{Name: "data", Path: "/data"}, {Name: "db", Path: "/data/db"}},
			Backup:  &Backup{Engine: BackupSQLite, File: "/data/db/app.db"},
		}, "db", "app.db", true},
		{"the longest volume wins, listed first", Service{
			Volumes: []Volume{{Name: "db", Path: "/data/db"}, {Name: "data", Path: "/data"}},
			Backup:  &Backup{Engine: BackupSQLite, File: "/data/db/app.db"},
		}, "db", "app.db", true},
		{"the mount itself", Service{
			Volumes: []Volume{{Name: "data", Path: "/data"}},
			Backup:  &Backup{Engine: BackupSQLite, File: "/data"},
		}, "", "", false},
		{"a path that only starts like the volume", Service{
			Volumes: []Volume{{Name: "data", Path: "/data"}},
			Backup:  &Backup{Engine: BackupSQLite, File: "/database/app.db"},
		}, "", "", false},
		{"no volume holds it", Service{
			Volumes: []Volume{{Name: "data", Path: "/data"}},
			Backup:  &Backup{Engine: BackupSQLite, File: "/other/app.db"},
		}, "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			vol, inside, ok := tc.svc.SQLiteFile()
			if ok != tc.wantOK || vol.Name != tc.wantVolume || inside != tc.wantInside {
				t.Errorf("SQLiteFile() = (%q, %q, %v), want (%q, %q, %v)", vol.Name, inside, ok, tc.wantVolume, tc.wantInside, tc.wantOK)
			}
		})
	}
}

func TestBackupScheduleNeverWords(t *testing.T) {
	tests := []struct {
		schedule  string
		automatic bool
	}{
		{"", true},
		{"0 3 * * *", true},
		{BackupScheduleNever, false},
		{"Never", true}, // refused by validation, but not the word
	}
	for _, tc := range tests {
		if got := (Backup{Schedule: tc.schedule}).Automatic(); got != tc.automatic {
			t.Errorf("Backup{Schedule: %q}.Automatic() = %v, want %v", tc.schedule, got, tc.automatic)
		}
	}
	if got := (Backup{}).ScheduleOrDefault(); got != DefaultBackupSchedule {
		t.Errorf("an empty schedule is %q, want the default %q", got, DefaultBackupSchedule)
	}
	if got := (Backup{Schedule: BackupScheduleNever}).ScheduleOrDefault(); got != BackupScheduleNever {
		t.Errorf("ScheduleOrDefault() = %q, want the stored word", got)
	}

	// A refused schedule says what else is allowed.
	for _, engine := range []string{BackupVolume, BackupSQLite} {
		for _, schedule := range []string{"daily", "99 * * * *"} {
			a := validApp()
			a.Services[1].Volumes = []Volume{{Name: "data", Path: "/data"}}
			a.Services[1].Backup = &Backup{Engine: engine, Schedule: schedule}
			if engine == BackupSQLite {
				a.Services[1].Backup.File = "/data/app.db"
			}
			err := Validate(a, validDeployment())
			if err == nil || !strings.Contains(err.Error(), `"never"`) {
				t.Errorf("%s schedule %q: error %v does not mention %q", engine, schedule, err, "never")
			}
		}
	}
}

func TestIdentityTTLOrDefault(t *testing.T) {
	if got := (Identity{}).TTLOrDefault(); got != 3600 {
		t.Errorf("default TTL = %d, want 3600", got)
	}
	if got := (Identity{TTLSeconds: 120}).TTLOrDefault(); got != 120 {
		t.Errorf("TTL = %d, want 120", got)
	}
}

// A port that isn't published, and has no protocol, marshals exactly as before
// spec 041, so no stored app's revision moves.
func TestPortWithoutPublishingJSONUnchanged(t *testing.T) {
	b, err := json.Marshal(Port{Name: "http", ContainerPort: 8080})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"name":"http","containerPort":8080}`; got != want {
		t.Errorf("json = %s, want %s", got, want)
	}
	b, err = json.Marshal(Port{Name: "turn", ContainerPort: 3478, Protocol: ProtocolTCPUDP, Published: 3478})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"name":"turn","containerPort":3478,"protocol":"tcp+udp","published":3478}`; got != want {
		t.Errorf("json = %s, want %s", got, want)
	}
}

func TestPortProtocol(t *testing.T) {
	tests := []struct {
		protocol string
		tcp      bool
	}{{"", true}, {ProtocolTCP, true}, {ProtocolUDP, false}, {ProtocolTCPUDP, true}}
	for _, tc := range tests {
		if got := (Port{Protocol: tc.protocol}).SpeaksTCP(); got != tc.tcp {
			t.Errorf("SpeaksTCP(%q) = %v, want %v", tc.protocol, got, tc.tcp)
		}
	}
	svc := Service{Ports: []Port{{Name: "a"}, {Name: "b", Published: 3478}}}
	if !svc.Publishes() || (Service{Ports: []Port{{Name: "a"}}}).Publishes() {
		t.Error("Publishes() is wrong")
	}
}

// Every reserved port says what holds it, so no refusal reads "is reserved: ".
func TestReservedPortsSayWhatUsesThem(t *testing.T) {
	for _, p := range ReservedPorts {
		if reservedPortUse(p) == "" {
			t.Errorf("reserved port %d has no explanation", p)
		}
	}
}

// manyRefs is a template secret with n refs, all used.
func manyRefs(n int) Secret {
	refs := map[string]SecretRef{}
	var tpl strings.Builder
	for i := 0; i < n; i++ {
		name := "r" + strings.Repeat("x", i)
		refs[name] = SecretRef{Provider: "bella", Path: "P"}
		tpl.WriteString("${" + name + "}")
	}
	return Secret{Name: "A", Template: tpl.String(), Refs: refs}
}

// A refused sysctl says why: namespaced ones only, the rest is the server's.
func TestSysctlMessages(t *testing.T) {
	err := CheckSysctls("services[0].sysctls", map[string]string{"kernel.shmmax": "1"})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "services[0].sysctls.kernel.shmmax" || !strings.Contains(fe.Message, "isn't namespaced: it can only be set on the server") {
		t.Errorf("kernel.shmmax: %v", err)
	}
	err = CheckUlimits("services[0].ulimits", map[string]Ulimit{"core": {}})
	if !errors.As(err, &fe) || !strings.Contains(fe.Message, "Caravana sets only memlock and nofile") {
		t.Errorf("core: %v", err)
	}
	// A limit written as one number is named by the limit itself.
	if err := CheckUlimit("services.web.ulimits.nofile", "nofile", Ulimit{Soft: 0, Hard: 0}, true); !errors.As(err, &fe) || fe.Field != "services.web.ulimits.nofile" {
		t.Errorf("single: %v", err)
	}
}

// A service without ulimits and sysctls stores the same JSON as before the feature, so no revision moves.
func TestLimitsOmittedFromJSON(t *testing.T) {
	b, err := json.Marshal(Service{Name: "web", Image: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "ulimits") || strings.Contains(string(b), "sysctls") {
		t.Errorf("JSON = %s", b)
	}
}

// A file's mode as Nomad's template takes it, and its secrets in order.
func TestFilePermsAndSecrets(t *testing.T) {
	for mode, want := range map[string]string{"": "0644", "640": "0640", "0600": "0600", "400": "0400"} {
		if got := (File{Mode: mode}).Perms(); got != want {
			t.Errorf("Perms(%q) = %q, want %q", mode, got, want)
		}
	}
	svc := Service{Files: []File{{Path: "/a", Secret: "B"}, {Path: "/b", Content: "x"}, {Path: "/c", Secret: "A"}, {Path: "/d", Secret: "B"}}}
	if got := svc.FileSecrets(); len(got) != 2 || got[0] != "B" || got[1] != "A" {
		t.Errorf("FileSecrets = %v", got)
	}
}

// A service without files stores the same JSON as before the feature.
func TestFilesOmittedFromJSON(t *testing.T) {
	b, _ := json.Marshal(Service{Name: "web", Image: "x"})
	if strings.Contains(string(b), "files") {
		t.Errorf("JSON = %s", b)
	}
}

// A file inside another file, in either order, is refused at the later one, in plain words.
func TestFileInsideAFileMessages(t *testing.T) {
	svc := Service{Name: "web", Image: "x"}
	for name, tc := range map[string]struct {
		files []File
		want  string
	}{
		"inside": {[]File{{Path: "/etc/app", Content: "a"}, {Path: "/etc/app/x.conf", Content: "b"}}, "/etc/app/x.conf is inside /etc/app, which is a file"},
		"folder": {[]File{{Path: "/etc/app/x.conf", Content: "b"}, {Path: "/etc/app", Content: "a"}}, "/etc/app is a folder of /etc/app/x.conf, another file"},
		"deeper": {[]File{{Path: "/a/b", Content: "a"}, {Path: "/a/b/c/d", Content: "b"}}, "/a/b/c/d is inside /a/b, which is a file"},
	} {
		svc.Files = tc.files
		_, err := validateFiles("services[0]", svc, 0)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != "services[0].files[1].path" || !strings.Contains(fe.Message, tc.want) {
			t.Errorf("%s: %v, want a field error on services[0].files[1].path saying %q", name, err, tc.want)
		}
	}
}

func TestHealthStartPeriodBounds(t *testing.T) {
	for _, sp := range []time.Duration{0, MinStartPeriod, 3 * time.Minute, 7*time.Minute + 30*time.Second, MaxStartPeriod} {
		a := validApp()
		a.Services[0].Health.StartPeriod = sp
		if err := Validate(a, validDeployment()); err != nil {
			t.Errorf("start period %v: %v", sp, err)
		}
	}
}
