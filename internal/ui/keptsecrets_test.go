package ui

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/compose"
)

// keptEnvRequest is shopRequest with a plain variable in web's environment, so the Variables
// page has a plain row of a kept file beside the secrets.
func keptEnvRequest() compose.Request {
	req := shopRequest()
	req.Compose = strings.Replace(shopCompose, "    expose: [\"80\"]\n", "    expose: [\"80\"]\n    environment:\n      LOG_LEVEL: info\n", 1)
	db := req.Services["db"]
	db.Secrets = append(db.Secrets, app.Secret{Name: "API_KEY", Value: new("other")})
	req.Services["db"] = db
	return req
}

// The Variables page of a kept file's app says where each kind is changed: the form is about
// secrets, the note and each plain row point at the file on Source, and the lede counts a row
// per service and name when there are several services.
func TestKeptFileVariablesSayWhereEachKindIsChanged(t *testing.T) {
	e, _ := deployShop(t, keptEnvRequest())
	_, body := e.get(t, "/apps/shop/variables")
	got := text(body)
	for _, want := range []string{
		"One row per service and name. A change deploys the app.",
		"This app is edited through its Compose file. Plain variables are written in the file: change them on Source. Secrets are kept outside the file, and are set and removed here.",
		"Add or change a secret",
		"The value is set as a secret and never shown again.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the page doesn't say %q", want)
		}
	}
	if strings.Contains(got, "Secrets can still be set") {
		t.Error("the page still has the old note")
	}
	link := `<a href="/apps/shop/configure/source" class="cv-vact-link" aria-label="Change LOG_LEVEL in the Compose file">change in the file</a>`
	if !strings.Contains(body, link) {
		t.Errorf("the plain row has no link to the file:\n%s", body)
	}
	if n := strings.Count(body, `class="cv-vact-link"`); n != 1 {
		t.Errorf("%d rows link to the file, want only LOG_LEVEL's", n)
	}
	if !strings.Contains(body, `cv-vars cv-vars-many cv-vars-file"`) {
		t.Error("the table doesn't widen its actions column for the link")
	}
}

// An app without a kept file keeps the form that sets both kinds, and no row links to a file.
func TestVariablesWithoutAFileKeepTheirForm(t *testing.T) {
	e, _ := shopEnv(t)
	_, body := e.get(t, "/apps/shop/variables")
	got := text(body)
	if !strings.Contains(got, "Add or change") || strings.Contains(got, "Add or change a secret") {
		t.Error("an app without a kept file should keep the heading Add or change")
	}
	if strings.Contains(body, "cv-vact-link") || strings.Contains(body, "cv-vars-file") {
		t.Error("an app without a kept file has no row that points at a file")
	}
}

// Source of a kept file's app lists the secrets kept outside the file, each name once with its
// services, and words the refusal of a secret's name in the file's environment at the file,
// for Preview and Deploy alike.
func TestKeptFileSourceListsSecretsAndRefusesThemInTheFile(t *testing.T) {
	e, rev := deployShop(t, keptEnvRequest())
	_, source := e.get(t, "/apps/shop/configure/source")
	note := "Secrets, kept outside the file: API_KEY (db, web), POSTGRES_PASSWORD (db). They're set in Variables & secrets. " +
		"A secret's name can't also be in the file's environment: to make it a plain variable, remove the secret first."
	if !strings.Contains(text(source), note) {
		t.Errorf("Source doesn't list the secrets:\n%s", text(source))
	}
	if !strings.Contains(source, `href="/apps/shop/variables"`) {
		t.Error("the note doesn't link to Variables & secrets")
	}

	file := strings.Replace(keptEnvRequest().Compose, "    image: postgres:17\n", "    image: postgres:17\n    environment:\n      POSTGRES_PASSWORD: x\n", 1)
	refusal := "POSTGRES_PASSWORD of db is a secret, so it can't also be in the file's environment. " +
		"Take the line out of the file, or remove the secret in Variables & secrets first."
	for _, step := range []string{"/apps/shop/compose/preview", "/apps/shop/compose"} {
		resp, body := e.postForm(t, step, url.Values{"revision": {rev}, "compose": {file}})
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", step, resp.StatusCode)
		}
		if !strings.Contains(text(body), refusal) {
			t.Errorf("%s: the refusal isn't worded at the file:\n%s", step, text(body))
		}
		if !strings.Contains(body, `aria-invalid="true" aria-describedby="compose-error"`) {
			t.Errorf("%s: the file isn't marked as the field at fault", step)
		}
		if strings.Contains(body, "secrets[0].name") || strings.Contains(text(body), "Caravana can't deploy this file") {
			t.Errorf("%s: the model's path is still drawn", step)
		}
		if strings.Contains(body, `formaction="/apps/shop/compose"`) || strings.Contains(body, `hx-post="/apps/shop/compose"`) {
			t.Errorf("%s: Deploy is offered for a refused file", step)
		}
	}
}
