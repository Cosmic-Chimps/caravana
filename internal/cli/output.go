package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
)

// printJSON writes an API answer as it came, with a final newline (and the
// token replaced, should the server have echoed it: the JSON stays valid, a
// token's characters need no escaping).
func (x *invocation) printJSON(body []byte) {
	text := x.client.Redact(string(body))
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	fmt.Fprint(x.Stdout, text)
}

// decode reads an API answer into v. An answer that isn't what the contract
// says is an error the caller reports.
func decode(r *apiclient.Reply, v any) error {
	if err := json.Unmarshal(r.Body, v); err != nil {
		return apiclient.BadAnswerf("Caravana's answer was not what this command expects: %v", err)
	}
	return nil
}

// print writes text built from what the server sent, with the token replaced
// should the server have echoed it: nothing of an answer reaches the output
// without passing here.
func (x *invocation) print(text string) {
	fmt.Fprint(x.Stdout, x.client.Redact(text))
}

// newTable makes an aligned text table; done writes it out.
func (x *invocation) newTable() (w *tabwriter.Writer, done func()) {
	var buf bytes.Buffer
	w = tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	return w, func() {
		w.Flush()
		x.print(buf.String())
	}
}

// clock reads a time of the API (RFC 3339) and writes it in UTC to the second:
// "2026-11-27 14:05:09Z". What isn't a time is returned as it is, "-" if empty.
func clock(s string) string {
	if s == "" {
		return "-"
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return s
	}
	return t.UTC().Format("2006-01-02 15:04:05Z")
}

// shortID is the first 8 characters of an ID, as the console shows a copy.
func shortID(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// oneLine puts text the server sent on one line, so a table or a message stays
// readable. Logs are not passed through it.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// warning is a deployment's warning.
type warning struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// deployment is the part of a deployment the commands read.
type deployment struct {
	ID        string    `json:"id"`
	AppID     string    `json:"appId"`
	Status    string    `json:"status"`
	Error     string    `json:"error"`
	Warnings  []warning `json:"warnings"`
	UpdatedAt string    `json:"updatedAt"`
	Progress  *struct {
		Wanted  int `json:"wanted"`
		Placed  int `json:"placed"`
		Healthy int `json:"healthy"`
	} `json:"progress"`
}

// summary is the status and, while rolling out, how many copies are healthy.
func (d deployment) summary() string {
	s := d.Status
	if p := d.Progress; p != nil && p.Wanted > 0 {
		s += fmt.Sprintf(", %d of %d copies healthy", p.Healthy, p.Wanted)
	}
	return s
}

// printDeployment is the text of a deployment the API just answered.
func (x *invocation) printDeployment(d deployment) {
	var b strings.Builder
	fmt.Fprintf(&b, "deployment %s of %s: %s\n", d.ID, d.AppID, d.summary())
	for _, w := range d.Warnings {
		if w.Field != "" {
			fmt.Fprintf(&b, "warning: %s: %s\n", oneLine(w.Field), oneLine(w.Message))
		} else {
			fmt.Fprintf(&b, "warning: %s\n", oneLine(w.Message))
		}
	}
	x.print(b.String())
}
