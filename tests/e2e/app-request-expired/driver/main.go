// Command driver plants the scene of app-request-expired.
//
//	driver drive <session.json>   plants the scene into the files of node2; prints the IDs as JSON
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarmplant"
)

// factsKey is the name of the fact in the session.
const factsKey = "app_request_expiry"

// driveTimeout bounds the whole of drive.
const driveTimeout = 60 * time.Second

// planted is the fact the oracle reads.
type planted struct {
	App   string `json:"app"`
	Host  string `json:"host"`
	Late  string `json:"late"`
	Fresh string `json:"fresh"`
}

func main() {
	if len(os.Args) != 3 || os.Args[1] != "drive" {
		fmt.Fprintln(os.Stderr, "usage: driver drive <session.json>")
		os.Exit(2)
	}
	if err := drive(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

// drive plants the scene into the files of node2: the user signs the
// membership of the host, and the keys of the scene sign the rest. The runner
// restarts node2 after it, and the set of node2 admits the files then.
//
// why node2: it links to node1, which holds the manager role and answers.
// why the user's token on node1: the user signs the membership, and node1 holds
// its key.
// why node1 as the subject: any identity is a valid subject of a request.
func drive(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	host, err := swarmplant.AsNode(s, "node2")
	if err != nil {
		return err
	}
	user, err := swarmplant.AsUser(s, "node1")
	if err != nil {
		return err
	}
	subject, err := swarmplant.AsNode(s, "node1")
	if err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(driveTimeout)
	defer cancel()

	scene, err := swarmplant.NewExpiryScene(ctx, user.Signer(), subject.ID)
	if err != nil {
		return fmt.Errorf("build the scene: %w", err)
	}
	if err = scene.Plant(ctx, host); err != nil {
		return fmt.Errorf("plant the scene: %w", err)
	}
	line, err := json.Marshal(map[string]any{factsKey: planted{
		App: scene.App.String(), Host: scene.Host.String(),
		Late: scene.Late.String(), Fresh: scene.Fresh.String(),
	}})
	if err != nil {
		return err
	}
	fmt.Println(string(line))
	return nil
}
