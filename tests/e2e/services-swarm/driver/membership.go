package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarm"
)

// membershipWait bounds how long the follow takes to reflect a member change.
// note: a carry to a new member retries on a capped backoff starting at 1s.
const membershipWait = 60 * time.Second

// membership opens a swarm follow on node1, joins the fresh node ssm_late
// through node1, then expels it, and prints which steps held as JSON facts.
func membership(path string) error {
	facts := map[string]bool{}
	err := membershipSteps(path, facts)
	out, _ := json.Marshal(map[string]any{"services_swarm_membership": facts})
	fmt.Println(string(out))
	return err
}

func membershipSteps(path string, facts map[string]bool) error {
	w, err := load(path)
	if err != nil {
		return err
	}
	s, err := loadSession(path)
	if err != nil {
		return err
	}
	late := s.Nodes["ssm_late"]
	lateID, err := astral.ParseIdentity(late.Identity)
	if err != nil {
		return err
	}
	const name = "latejoin"

	_, cli, err := w.consumer()
	if err != nil {
		return err
	}
	f := servicescli.New(nil, cli)
	providerID, cl, err := w.app(connect(late.Endpoint, late.Token), late)
	if err != nil {
		return err
	}
	provider := &evaluated{}
	b, err := cl.AdvertiseOpen(w.ctx, []string{name}, true, provider.offer)
	if err != nil {
		return err
	}
	defer b.Close()

	watch, err := f.WatchIn(w.ctx, services.ReachSwarm, []string{name})
	if err != nil {
		return err
	}
	defer watch.Close()
	if err := holds(watch); err != nil {
		return err
	}

	if _, err := swarm.JoinAndAnswer(w.ctx, w.n1, late, s.Facts.UserToken); err != nil {
		return fmt.Errorf("join: %w", err)
	}
	if err := step(facts, "late_join_reaches_open_follow", holdsWithin(watch, membershipWait, providerID.String()+"/"+name)); err != nil {
		return err
	}

	users := userclient.New(w.node1, connect(w.n1.Endpoint, s.Facts.UserToken))
	if _, err := users.Expel(w.ctx, lateID); err != nil {
		return fmt.Errorf("expel: %w", err)
	}
	return step(facts, "expulsion_removes_from_open_follow", holdsWithin(watch, membershipWait))
}

// session is the part of the session view the membership flow reads beyond
// node1 and node2.
type session struct {
	Nodes map[string]node `json:"nodes"`
	Facts struct {
		UserToken string `json:"user_token"`
	} `json:"facts"`
}

func loadSession(path string) (session, error) {
	var s session
	raw, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(raw, &s)
}
