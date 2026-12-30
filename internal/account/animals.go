package account

import (
	"context"
	"github.com/oppositenum/maolaile/internal/store"
)

func (d *Directory) AnimalPlan(ctx context.Context) (store.AnimalPlan, error) {
	return d.store.AnimalPlan(ctx)
}
func (d *Directory) SaveAnimalPlan(ctx context.Context, p store.AnimalPlan) error {
	return d.store.SaveAnimalPlan(ctx, p)
}

func (d *Directory) SaveFamilyCount(ctx context.Context, family, value string) error {
	return d.store.SaveFamilyCount(ctx, family, value)
}

// GuildLeader resolves the authenticated workspace's owner from the scoped
// directory. The request may select a mode but never supplies the leader ID.
func (d *Directory) GuildLeader(family string) string {
	if family == "" || family == "0" {
		return ""
	}
	owner := d.store.OwnerID()
	if rt, ok := d.Get(owner); ok && rt.Snapshot().FamilyID == family {
		return owner
	}
	return ""
}
func (d *Directory) OwnerID() string { return d.store.OwnerID() }
