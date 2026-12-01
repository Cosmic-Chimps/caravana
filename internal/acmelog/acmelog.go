// Package acmelog reads why Traefik couldn't get a certificate from its own log
// (task 42f9). Traefik logs one "Unable to obtain ACME certificate for
// domains" error per failed order, and its text holds the ACME problem the CA
// answered. This package keeps only what is safe to store and show: the problem
// type, the HTTP status, the address a connection problem names, a rate limit's
// retry time, the time of the line and the domains. The rest of the text (the
// challenge token in a URL, the account URL, the detail sentence) is read past
// and dropped: nothing here returns, logs or wraps the raw line.
//
// The package is pure: standard library and package logline only.
package acmelog

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/logline"
)

// Problem is what a CA said about one failed order.
type Problem struct {
	// Type is the ACME problem type without its "urn:ietf:params:acme:error:"
	// prefix ("connection", "rateLimited"); "" when the text had none.
	Type string
	// Status is the HTTP status the CA answered; 0 when the text had none.
	Status int
	// Address is the address the problem detail starts with ("203.0.113.7:
	// Timeout during connect"): the one the CA tried; invalid when there is none.
	Address netip.Addr
	// RetryAfter is when a rate limit ends, as the CA said; zero when it didn't.
	RetryAfter time.Time
}

// Failure is one failed order, read from one log line.
type Failure struct {
	// At is the time of the line; zero when the line has none that reads.
	At time.Time
	// Domains are the domains the order was for, lower case host names.
	Domains []string
	// Whole is the problem read from the whole error text.
	Whole Problem
	// PerHost are the problems the error names one by one ("[host] acme: error:
	// ..."), by lower case host.
	PerHost map[string]Problem
}

// For is the problem of one host of the failure: the one the error names for
// that host, else the one read from the whole error. ok is false when host is
// not one of the failure's domains.
func (f Failure) For(host string) (Problem, bool) {
	host = strings.ToLower(host)
	if p, ok := f.PerHost[host]; ok {
		return p, true
	}
	for _, d := range f.Domains {
		if d == host {
			return f.Whole, true
		}
	}
	return Problem{}, false
}

const (
	typePrefix = "urn:ietf:params:acme:error:"
	messageOne = "Unable to obtain ACME certificate for domain"
)

var (
	typeRE      = regexp.MustCompile(`^[A-Za-z]{1,40}$`)
	statusRE    = regexp.MustCompile(`acme: error: ([0-9]{3})\b`)
	retryRE     = regexp.MustCompile(`retry after ([0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}) UTC`)
	perHostRE   = regexp.MustCompile(`^\[([^\]\s]+)\]\s*(.*)$`)
	domainsInRE = regexp.MustCompile(`for the domains? \[([^\]]*)\]`)
)

// Parse reads one line of Traefik's log. It reports false for every line that
// isn't a failed order, in either of Traefik's formats (the common one, with or
// without colour codes, and JSON).
func Parse(line string) (Failure, bool) {
	line = strings.TrimSpace(logline.StripANSI(line))
	if !strings.Contains(line, messageOne) {
		return Failure{}, false
	}
	var (
		at      time.Time
		errText string
		domains []string
	)
	if strings.HasPrefix(line, "{") {
		var j struct {
			Message string `json:"message"`
			Error   string `json:"error"`
			Time    string `json:"time"`
			Domains any    `json:"domains"`
		}
		if json.Unmarshal([]byte(line), &j) != nil || !strings.HasPrefix(j.Message, messageOne) {
			return Failure{}, false
		}
		at = parseTime(j.Time)
		errText = j.Error
		switch d := j.Domains.(type) {
		case []any:
			for _, v := range d {
				if s, ok := v.(string); ok {
					domains = append(domains, s)
				}
			}
		case string:
			domains = splitDomains(d)
		}
	} else {
		first, _, _ := strings.Cut(line, " ")
		at = parseTime(first)
		if !strings.Contains(line, "ERR ") && !strings.Contains(line, "level=error") {
			return Failure{}, false
		}
		errText = fieldValue(line, "error=")
		if rest, ok := strings.CutPrefix(fieldRest(line, "domains="), "["); ok {
			list, _, _ := strings.Cut(rest, "]")
			domains = splitDomains(list)
		}
	}
	if len(domains) == 0 {
		// The error text names them too: "for the domains [a b]".
		if m := domainsInRE.FindStringSubmatch(errText); m != nil {
			domains = splitDomains(m[1])
		}
	}
	domains = cleanDomains(domains)
	if len(domains) == 0 {
		return Failure{}, false
	}

	f := Failure{At: at, Domains: domains, Whole: problemOf(errText), PerHost: perHost(errText, domains)}
	return f, true
}

// perHost reads the problems the error names one domain at a time. lego v5
// writes "one or more domains had a problem: [a.example.com: <err>] [b.example.com:
// <err>]" on one line, and an <err> may hold brackets itself, so the text is cut
// at the markers "[<domain>: " of the line's own domains and not at brackets.
// Older lego wrote "[a.example.com] <err>" one per line: that form is read only
// when no marker is found.
func perHost(errText string, domains []string) map[string]Problem {
	out := map[string]Problem{}
	type mark struct {
		host  string
		start int // where the marker begins
		body  int // where its error text begins
	}
	var marks []mark
	for _, d := range domains {
		marker := "[" + d + ": "
		if i := strings.Index(errText, marker); i >= 0 {
			marks = append(marks, mark{d, i, i + len(marker)})
		}
	}
	slices.SortFunc(marks, func(a, b mark) int { return a.start - b.start })
	for i, m := range marks {
		end := len(errText)
		if i+1 < len(marks) {
			end = marks[i+1].start
		}
		out[m.host] = problemOf(errText[m.body:end])
	}
	if len(marks) > 0 {
		return out
	}
	for part := range strings.SplitSeq(errText, "\n") {
		m := perHostRE.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil {
			continue
		}
		if host := strings.ToLower(m[1]); validHost(host) {
			out[host] = problemOf(m[2])
		}
	}
	return out
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// fieldRest is the line from the value of key on ("" when there is no key).
// The key must start the line or follow a space.
func fieldRest(line, key string) string {
	for i := 0; i+len(key) <= len(line); i++ {
		if strings.HasPrefix(line[i:], key) && (i == 0 || line[i-1] == ' ') {
			return line[i+len(key):]
		}
	}
	return ""
}

// fieldValue is the value of key: a quoted string unquoted, else the text up to
// the next " ACME CA=" or " domains=" field (an error text has spaces and is
// quoted by Traefik, but a log that wasn't is read as far as it plainly goes).
func fieldValue(line, key string) string {
	rest := fieldRest(line, key)
	if rest == "" {
		return ""
	}
	if rest[0] == '"' {
		for i := 1; i < len(rest); i++ {
			switch rest[i] {
			case '\\':
				i++
			case '"':
				if s, err := strconv.Unquote(rest[:i+1]); err == nil {
					return s
				}
				return strings.ReplaceAll(rest[1:i], `\n`, "\n")
			}
		}
		return strings.ReplaceAll(rest[1:], `\n`, "\n")
	}
	for _, stop := range []string{" ACME CA=", " acmeCA=", " domains="} {
		if i := strings.Index(rest, stop); i >= 0 {
			rest = rest[:i]
		}
	}
	return rest
}

func splitDomains(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '"' || r == '\'' })
}

func cleanDomains(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if !validHost(d) || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// validHost is a lower case host name: labels of letters, digits and inner
// hyphens with at least one dot (a wildcard's "*." is allowed in front).
func validHost(h string) bool {
	h = strings.TrimPrefix(h, "*.")
	// A certificate is for a name with a dot; "not a host" read as three words
	// is not three domains.
	if h == "" || len(h) > 253 || !strings.Contains(h, ".") {
		return false
	}
	for label := range strings.SplitSeq(h, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	_, err := netip.ParseAddr(h)
	return err != nil
}

// problemOf reads the problem out of one piece of error text. Only the fields
// of Problem are taken; the detail sentence is never kept.
func problemOf(text string) Problem {
	var p Problem
	if m := statusRE.FindStringSubmatch(text); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 100 && n <= 599 {
			p.Status = n
		}
	}
	i := strings.Index(text, typePrefix)
	if i < 0 {
		return p
	}
	rest := text[i+len(typePrefix):]
	end := 0
	for end < len(rest) && ((rest[end] >= 'a' && rest[end] <= 'z') || (rest[end] >= 'A' && rest[end] <= 'Z')) {
		end++
	}
	if t := rest[:end]; typeRE.MatchString(t) {
		p.Type = t
	}
	// The detail follows " :: ". It is read for an address at its start and for
	// a rate limit's end, and dropped.
	detail := rest[end:]
	if d, ok := strings.CutPrefix(detail, " :: "); ok {
		if tok, _, _ := strings.Cut(d, " "); strings.HasSuffix(tok, ":") {
			if a, err := netip.ParseAddr(strings.TrimSuffix(tok, ":")); err == nil {
				p.Address = a.Unmap()
			}
		}
	}
	if p.Type == "rateLimited" {
		if m := retryRE.FindStringSubmatch(detail); m != nil {
			if t, err := time.Parse("2006-01-02 15:04:05", m[1]); err == nil {
				p.RetryAfter = t.UTC()
			}
		}
	}
	return p
}

// Explain is the problem as a clause after "<Issuer> refused: ". Callers add a
// rate limit's retry time themselves, in their own clock words.
func Explain(p Problem) string {
	switch p.Type {
	case "":
		return "it didn't issue a certificate, and the log doesn't say why"
	case "dns":
		return "it couldn't look up the domain's DNS record"
	case "connection":
		if p.Address.IsValid() {
			return "it couldn't connect to " + p.Address.String() + ", the address DNS gave it"
		}
		return "it couldn't connect to the address DNS gave it"
	case "unauthorized", "incorrectResponse":
		return "another server, or a redirect of /.well-known/acme-challenge/, answered its check instead of Traefik"
	case "tls":
		return "the connection for its check failed in TLS: something redirects http to https before Traefik"
	case "caa":
		return "the domain's CAA record doesn't allow this issuer"
	case "rateLimited":
		return "too many failed checks for this domain: it allows 5 an hour"
	case "rejectedIdentifier":
		return "it won't issue a certificate for this name"
	case "serverInternal":
		return "it had an error on its side"
	}
	return "it answered with the ACME error " + p.Type
}

// Clause is the problem as a clause that follows the issuer's name ("Let's Encrypt couldn't connect
// to 203.0.113.7, the address DNS gave it"): the needs-you item's and the notification's words, one
// sentence after the domain. A rate limit's end is added by callers.
func Clause(p Problem) string {
	switch p.Type {
	case "":
		return "didn't issue a certificate, and the log doesn't say why"
	case "dns":
		return "couldn't look up the domain's DNS record"
	case "connection":
		if p.Address.IsValid() {
			return "couldn't connect to " + p.Address.String() + ", the address DNS gave it"
		}
		return "couldn't connect to the address DNS gave it"
	case "unauthorized", "incorrectResponse":
		return "got its check answered by another server, or by a redirect of /.well-known/acme-challenge/"
	case "tls":
		return "couldn't finish its check: something redirects http to https in front of this host"
	case "caa":
		return "found a CAA record that doesn't allow it"
	case "rateLimited":
		return "is limiting this domain after too many failed checks"
	case "rejectedIdentifier":
		return "won't issue a certificate for this name"
	case "serverInternal":
		return "had an error on its side"
	}
	return "answered with the ACME error " + p.Type
}
