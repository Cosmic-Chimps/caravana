package main

// chromeTab is a headless Chrome the lab drives over the DevTools protocol, for the few checks that
// need the console's own script (console.js) to run: the other console steps speak HTTP the way a
// browser does, but run no JavaScript. It talks to Chrome over gorilla/websocket, already a
// dependency, so no browser-driving module is added. A machine without Chrome skips these checks with
// a note; CARAVANA_CHROME names the browser's binary when it isn't found by itself.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type chromeTab struct {
	conn *websocket.Conn
	next int
}

// chromePath is Chrome's binary: CARAVANA_CHROME, else a Chrome or Chromium on PATH, else macOS's.
func chromePath() string {
	if p := os.Getenv("CARAVANA_CHROME"); p != "" {
		return p
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	const mac = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if _, err := os.Stat(mac); err == nil {
		return mac
	}
	return ""
}

// startBrowser starts a headless Chrome with an empty profile of its own, and connects to its one
// tab. The browser is stopped and its profile removed when the test ends.
func startBrowser(t *testing.T) *chromeTab {
	t.Helper()
	path := chromePath()
	if path == "" {
		t.Skip("no Chrome found (set CARAVANA_CHROME): the console's script isn't checked")
	}
	profile := t.TempDir()
	cmd := exec.Command(path, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+profile,
		"--no-first-run", "--no-default-browser-check", "--disable-gpu", "--disable-extensions", "about:blank")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Chrome: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	// Chrome writes the port it chose into the profile, once it listens.
	var port int
	deadline := time.Now().Add(20 * time.Second)
	for port == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Chrome didn't say its DevTools port within 20 s")
		}
		if f, err := os.Open(filepath.Join(profile, "DevToolsActivePort")); err == nil {
			sc := bufio.NewScanner(f)
			if sc.Scan() {
				port, _ = strconv.Atoi(strings.TrimSpace(sc.Text()))
			}
			_ = f.Close()
		}
		if port == 0 {
			time.Sleep(100 * time.Millisecond)
		}
	}

	var tabs []struct {
		Type string `json:"type"`
		WS   string `json:"webSocketDebuggerUrl"`
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", port))
	if err != nil {
		t.Fatalf("list Chrome's tabs: %v", err)
	}
	err = json.NewDecoder(resp.Body).Decode(&tabs)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read Chrome's tabs: %v", err)
	}
	for _, tab := range tabs {
		if tab.Type == "page" {
			conn, _, err := websocket.DefaultDialer.Dial(tab.WS, nil)
			if err != nil {
				t.Fatalf("connect to Chrome's tab: %v", err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			return &chromeTab{conn: conn}
		}
	}
	t.Fatal("Chrome has no tab")
	return nil
}

// call sends one DevTools command and waits for its answer, skipping the events Chrome sends between.
func (b *chromeTab) call(method string, params any) (json.RawMessage, error) {
	b.next++
	id := b.next
	if err := b.conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	_ = b.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		var msg struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := b.conn.ReadJSON(&msg); err != nil {
			return nil, err
		}
		if msg.ID != id {
			continue
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, msg.Error.Message)
		}
		return msg.Result, nil
	}
}

func (b *chromeTab) must(t *testing.T, method string, params any) {
	t.Helper()
	if _, err := b.call(method, params); err != nil {
		t.Fatal(err)
	}
}

// eval runs a JavaScript expression in the page and returns its value as JSON. A page that is
// navigating has no context to run it in, which is an error the callers that wait retry.
func (b *chromeTab) eval(expr string) (json.RawMessage, error) {
	raw, err := b.call("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true})
	if err != nil {
		return nil, err
	}
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.Exception != nil {
		return nil, fmt.Errorf("%s: %s", expr, out.Exception.Text)
	}
	return out.Result.Value, nil
}

// text is the string value of expr, failing the test when it can't be read.
func (b *chromeTab) text(t *testing.T, expr string) string {
	t.Helper()
	raw, err := b.eval(expr)
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("%s = %s, want a string", expr, raw)
	}
	return s
}

// waitTrue waits until expr is true in the page, and says whether it became so within the time.
func (b *chromeTab) waitTrue(expr string, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if raw, err := b.eval(expr); err == nil && string(raw) == "true" {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}
