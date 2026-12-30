// Package guild coordinates work across account queues without handling
// HTTP requests, credentials or game commands.
package guild

import (
	"github.com/oppositenum/maolaile/internal/runtime"
	"strings"
	"sync"
)

const parallelGuilds = 3

// RunPullOrder gives each index to run exactly once. Normal members of one
// guild are sequential. Followers wait independently so teammates can join.
// Their actual board access shares the same gate as manual and scheduled pulls.
func RunPullOrder(group []runtime.Snapshot, first map[string]bool, leader string, run func(int)) {
	// Let the owner establish a team before other workers look for seats.
	if leader != "" {
		for i, a := range group {
			if a.ID == leader {
				run(i)
				break
			}
		}
	}
	for _, high := range []bool{true, false} {
		var wg sync.WaitGroup
		byGuild := map[string][]int{}
		for i, a := range group {
			if a.ID == leader || first[a.ID] != high {
				continue
			}
			if strings.TrimSpace(a.FollowUIDs) != "" {
				wg.Go(func() { run(i) })
			} else {
				byGuild[a.FamilyID] = append(byGuild[a.FamilyID], i)
			}
		}
		slots := make(chan struct{}, parallelGuilds)
		for _, indices := range byGuild {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				for _, i := range indices {
					run(i)
				}
			})
		}
		wg.Wait()
	}
}
