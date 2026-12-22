package deploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"

	"github.com/hashicorp/nomad/api"
	"golang.org/x/crypto/bcrypt"
)

// Team-only domains (feature 023). A domain with TeamOnly gets HTTP basic auth
// in front of it, with one shared password and the user "team". Traefik's
// basicauth middleware takes htpasswd lines, so the password is kept as a
// bcrypt hash: in SQLite as a verifier, and here in the Nomad Variable that
// Traefik's job renders into its file provider (a middleware named
// "<router>-auth@file", see plan.md). The password itself is shown once and
// never stored.

// TraefikVariablePath is the Nomad Variable Traefik's own job reads: the job
// "traefik" can read nomad/jobs/traefik without any ACL policy.
const TraefikVariablePath = "nomad/jobs/traefik"

// teamMarkerItem keeps the variable alive while no domain is Team only: Nomad
// refuses a variable with no items (as the registries' credential variables
// do), and Traefik's template needs the variable to exist.
const teamMarkerItem = "CARAVANA_TEAM"

// TeamUser is the user name of every Team-only domain.
const TeamUser = "team"

// teamBcryptCost is bcrypt's cost for the htpasswd hash. 10 is bcrypt's own
// default and what htpasswd -B uses; Traefik checks it on every request to the
// domain, so a higher cost would slow every page.
const teamBcryptCost = 10

// OrderItem is the item of the variable that makes Traefik order its missing
// certificates again (task 42f9). Traefik's ACME provider orders a router's
// certificate again only when its dynamic configuration changes, and a first
// order that failed (DNS wasn't pointing here yet) leaves the router without a
// certificate for good. The team.yml template renders every "-auth" item as a
// basicAuth middleware, which no router uses, so writing a new value here
// changes the configuration and nothing else: no restart, no job change (lab,
// Traefik 3.7.13: an order about 30 s later, nothing else logged). The item is
// a nudge and holds no secret: its value is the bcrypt hash of random bytes
// nobody keeps, never checked since no router uses the middleware. Its name has
// a "_", which no app ID has, so it can't be a Team-only router's "-auth".
const OrderItem = "caravana_order-auth"

// SyncTeamPasswords makes the variable nomad/jobs/traefik hold exactly
// entries: the key is the middleware name ("<router>-auth") and the value is
// its htpasswd line ("team:<hash>", from TeamLine). Whatever the variable held
// before is replaced, so a removed domain's line goes away. With no entries it
// holds a marker item only. The one item it keeps is OrderItem, the owner's
// "Try again": dropping it would change Traefik's configuration and start an
// order nobody asked for.
func (d *Deployer) SyncTeamPasswords(ctx context.Context, entries map[string]string) error {
	items := maps.Clone(entries)
	if items == nil {
		items = map[string]string{}
	}
	if current, found, err := d.readVariableIfAny(ctx, TraefikVariablePath); err != nil {
		return err
	} else if found {
		if v, ok := current[OrderItem]; ok {
			items[OrderItem] = v
		}
	}
	if len(items) == 0 {
		items[teamMarkerItem] = "none"
	}
	return d.writeVariable(ctx, TraefikVariablePath, items)
}

// TeamPasswordsHeld says whether the variable holds exactly entries, as SyncTeamPasswords would have written
// them: a look for a caller whose write wasn't answered, so it may or may not have landed. The items that are no
// entry (OrderItem and the marker) don't count.
func (d *Deployer) TeamPasswordsHeld(ctx context.Context, entries map[string]string) (bool, error) {
	items, _, err := d.readVariableIfAny(ctx, TraefikVariablePath)
	if err != nil {
		return false, err
	}
	held := maps.Clone(items)
	delete(held, OrderItem)
	delete(held, teamMarkerItem)
	return maps.Equal(held, entries), nil
}

// OrderCertificates makes Traefik order again every certificate it lacks: it
// writes a new value into OrderItem, the other items kept as they are. The
// value is a valid htpasswd line (the template turns it into a middleware that
// Traefik parses) and differs every time, so the configuration always changes.
// The write checks the variable's index and, when someone wrote it in between,
// reads it and tries once more. The caller holds the Team-only lock.
func (d *Deployer) OrderCertificates(ctx context.Context) error {
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return fmt.Errorf("order certificates: %w", err)
	}
	// MinCost: the line is never checked, it only has to parse.
	hash, err := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(secret)), bcrypt.MinCost)
	if err != nil {
		return fmt.Errorf("order certificates: %w", err)
	}
	line := "order:" + string(hash)

	ctx, done := limitWrite(ctx)
	defer done()
	for attempt := 0; ; attempt++ {
		v, _, err := d.nomad.Variables().Peek(TraefikVariablePath, (&api.QueryOptions{}).WithContext(ctx))
		if err != nil {
			return d.volumeError("read "+TraefikVariablePath, err)
		}
		next := &api.Variable{Path: TraefikVariablePath, Items: map[string]string{}}
		if v != nil {
			maps.Copy(next.Items, v.Items)
			next.ModifyIndex = v.ModifyIndex
		}
		next.Items[OrderItem] = line
		_, _, err = d.nomad.Variables().CheckedUpdate(next, (&api.WriteOptions{}).WithContext(ctx))
		var conflict api.ErrCASConflict
		if errors.As(err, &conflict) && attempt == 0 {
			continue
		}
		if err != nil {
			return d.volumeError("write "+TraefikVariablePath, err)
		}
		return nil
	}
}

// TeamPasswordHash is the bcrypt hash of a Team-only domain's password, the
// verifier Caravana stores. It is never the password.
func TeamPasswordHash(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), teamBcryptCost)
	if err != nil {
		return "", fmt.Errorf("hash the team password: %w", err)
	}
	return string(h), nil
}

// CheckTeamPassword reports whether password matches hash.
func CheckTeamPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// TeamLine is the htpasswd line for a hash: what Traefik's basic auth reads.
func TeamLine(hash string) string {
	return TeamUser + ":" + hash
}
