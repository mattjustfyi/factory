// Package factoryfloor answers the factory floor's page. It asks each machine
// what it's doing and passes the answers on. Nothing comes from the graph,
// Restate, Redpanda or the data hub, so the floor still shows the machines when
// any of those is down.
package factoryfloor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/mattjustfyi/factory/internal/sim"
)

// machines are the ones on the floor, the same as the page draws.
var machines = []string{"mixer-1", "oven-1", "mixer-2", "oven-2"}

const (
	// timeout is how long a machine has to answer. It's short, as the page asks
	// every second.
	timeout = 800 * time.Millisecond
	// maxStatus caps how much of an answer is read.
	maxStatus = 16 << 10
)

// Machine is one machine as the page gets it. Status is null if the machine
// didn't answer.
type Machine struct {
	Equipment string           `json:"equipment"`
	Status    *sim.PanelStatus `json:"status"`
}

// address is a machine's status on its Kubernetes Service.
func address(machine string) string {
	return "http://" + machine + ":8081/status"
}

// Handler serves the state of every machine on the floor.
func Handler() http.Handler {
	return handler(address)
}

func handler(address func(string) string) http.Handler {
	client := &http.Client{Timeout: timeout}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := make([]Machine, len(machines))
		var wg sync.WaitGroup
		for i, id := range machines {
			wg.Add(1)
			go func() {
				defer wg.Done()
				answer[i] = Machine{Equipment: id}
				// Not logged: a machine that's off would fill the log, and the
				// page says it isn't answering.
				if status, err := ask(r.Context(), client, address(id)); err == nil {
					answer[i].Status = status
				}
			}()
		}
		wg.Wait()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]any{"machines": answer})
	})
}

// ask reads one machine's status. Only the fields of sim.PanelStatus are kept,
// so nothing else a machine says reaches the public page.
func ask(ctx context.Context, client *http.Client, url string) (*sim.PanelStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("factoryfloor: %s", resp.Status)
	}
	var status sim.PanelStatus
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxStatus)).Decode(&status); err != nil {
		return nil, err
	}
	return &status, nil
}
