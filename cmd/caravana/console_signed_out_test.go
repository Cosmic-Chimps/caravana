package main

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"
)

// signedOutPage: an open page whose sign-in ends doesn't stay with its data on it (task 8d67). In a
// headless Chrome, so console.js runs:
//
//   - the Apps home, nothing typed: the session ends, the next part the page asks for answers 401,
//     and the page goes to /login?next=%2Fapps&expired=1 at once, without waiting for the stream;
//   - Operator › Updates with its settings form changed: the session ends, and whichever says so
//     first (the stream's "ended" at its re-check, within 30 s, or a part the page refreshes on a
//     notice) leaves the page where it is: the panel is shown, the changed form is still there with
//     its change, and the rest of the page is hidden and inert.
//
// Each case signs in a session of its own and ends it with POST /logout, so the steps' own session
// goes on.
func (c *console) signedOutPage(t *testing.T) {
	b := startBrowser(t)
	base := c.g.target.API

	t.Run("nothing typed", func(t *testing.T) {
		session := c.ownSession(t)
		b.openWith(t, base, session, "/apps")
		c.endSession(t, session)
		if _, err := b.eval(`htmx.ajax("GET", "/parts/apps", {source: document.body, swap: "none"}); true`); err != nil {
			t.Fatal(err)
		}
		if !b.waitTrue(`location.pathname === "/login"`, 10*time.Second) {
			t.Fatalf("the page is still at %s 10 s after its session ended, want /login", b.text(t, "location.href"))
		}
		if got, want := b.text(t, "location.search"), "?next=%2Fapps&expired=1"; got != want {
			t.Errorf("the sign-in page's query = %q, want %q (it comes back to the page)", got, want)
		}
	})

	t.Run("something typed", func(t *testing.T) {
		session := c.ownSession(t)
		b.openWith(t, base, session, "/ops/updates")
		if raw, err := b.eval(`!!document.querySelector("#up-settings input[name=checkEnabled]")`); err != nil || string(raw) != "true" {
			t.Fatalf("Operator › Updates has no settings form to change (%v)", err)
		}
		b.must(t, "Runtime.evaluate", map[string]any{"expression": `document.querySelector("#up-settings input[name=checkEnabled]").click()`})
		was := b.text(t, `String(document.querySelector("#up-settings input[name=checkEnabled]").checked)`)
		c.endSession(t, session)
		if !b.waitTrue(`document.querySelector("[data-live-indicator]").dataset.state === "signed-out"`, 45*time.Second) {
			t.Fatal("the live indicator didn't say signed out within 45 s of the session's end")
		}
		time.Sleep(time.Second) // a navigation, if there were one, would have started
		if got := b.text(t, "location.pathname"); got != "/ops/updates" {
			t.Fatalf("the page went to %s, want it to stay on /ops/updates with the change on it", got)
		}
		for _, check := range []struct{ expr, what string }{
			{`!document.querySelector("[data-signed-out]").hidden`, "the panel is shown"},
			{`document.querySelector("[data-signed-out]").getAttribute("role") === "alert"`, "the panel is an alert"},
			{`document.querySelector("[data-signed-out]").textContent.includes("Your sign-in ended.")`, "the panel says the sign-in ended"},
			{`document.getElementById("up-settings").offsetParent !== null`, "the changed form is still in view"},
			{`!document.getElementById("up-settings").closest("[inert]")`, "the changed form can still be used"},
			{`document.querySelectorAll("#main [inert][hidden]").length > 0`, "the rest of the page is hidden and inert"},
			{`document.querySelector("[data-signed-out] a[target=_blank][data-signed-out-new-tab]").getAttribute("href") === "/login?next=%2Fsigned-in&expired=1"`, "the new tab's sign-in lands on /signed-in"},
			{`document.querySelector("[data-signed-out-leave]").getAttribute("href") === "/login?next=%2Fops%2Fupdates&expired=1"`, "leaving comes back to the page"},
		} {
			if raw, err := b.eval(check.expr); err != nil || string(raw) != "true" {
				t.Errorf("after the sign-in ended with a change on the page, want: %s (%s = %s, %v)", check.what, check.expr, raw, err)
			}
		}
		if got := b.text(t, `String(document.querySelector("#up-settings input[name=checkEnabled]").checked)`); got != was {
			t.Errorf("the checkbox changed was %s, now %s: the change was lost", was, got)
		}
	})

	t.Run("signed in again", func(t *testing.T) {
		resp, body := c.get(t, "/signed-in")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "You&#39;re signed in again. Close this tab") {
			t.Errorf("GET /signed-in = %d, want 200 saying the sign-in worked:\n%s", resp.StatusCode, body)
		}
	})
}

// ownSession signs in a session of the steps' admin apart from the steps' own, and returns its cookie.
func (c *console) ownSession(t *testing.T) *http.Cookie {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	web := &http.Client{Jar: jar, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := web.PostForm(c.g.target.API+"/login", url.Values{"email": {c.email}, "password": {c.password}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /login = %d, want 303", resp.StatusCode)
	}
	for _, cookie := range resp.Cookies() {
		if strings.HasSuffix(cookie.Name, "caravana_session") {
			return cookie
		}
	}
	t.Fatal("POST /login set no session cookie")
	return nil
}

// endSession signs that session out, as the person would in another tab.
func (c *console) endSession(t *testing.T, session *http.Cookie) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, c.g.target.API+"/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(session)
	resp, err := (&http.Client{Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /logout = %d, want 303", resp.StatusCode)
	}
}

// openWith opens path in the browser with that session, and waits for the page's live stream.
func (b *chromeTab) openWith(t *testing.T, base string, session *http.Cookie, path string) {
	t.Helper()
	b.must(t, "Network.setCookie", map[string]any{"name": session.Name, "value": session.Value, "url": base, "httpOnly": true})
	b.must(t, "Page.navigate", map[string]any{"url": base + path})
	if !b.waitTrue(`location.pathname === "`+path+`" && document.querySelector("[data-live-indicator]")?.dataset.state === "live"`, 20*time.Second) {
		t.Fatalf("%s didn't open with its live stream within 20 s (at %s)", path, b.text(t, "location.href"))
	}
}
