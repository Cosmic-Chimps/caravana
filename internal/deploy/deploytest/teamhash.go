package deploytest

import (
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// CheapTeamHash is deploy.TeamPasswordHash at bcrypt's lowest cost, for a service whose deploys have a short test
// budget: a Team-only password's hash at cost 10 takes seconds under -race on a loaded machine, inside a deploy's
// one-second test budget (task cqfb). deploy.CheckTeamPassword reads any cost.
func CheapTeamHash(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return "", fmt.Errorf("hash the team password: %w", err)
	}
	return string(h), nil
}
