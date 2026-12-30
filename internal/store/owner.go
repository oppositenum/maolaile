package store

import (
	"context"
	"errors"
	"strconv"
)

var ErrOwnership = errors.New("账号归属不符或未指定主号")

// Reject noncanonical forms before MySQL can coerce them to another ID.
func validAccountID(id string) bool {
	n, err := strconv.ParseUint(id, 10, 32)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}

// Only a root store can select a new owner. An invalid scope stays closed.
func (s *AccountStore) ForOwner(id string) *AccountStore {
	scoped := *s
	if !validAccountID(id) || (s.owner != "" && s.owner != id) {
		scoped.owner = "0"
	} else {
		scoped.owner = id
	}
	return &scoped
}

func (s *AccountStore) OwnerID() string { return s.owner }

func (s *AccountStore) Owners(ctx context.Context) ([]string, error) {
	if s.owner != "" {
		return nil, ErrOwnership
	}
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT owner_id FROM tokens WHERE owner_id > 0 ORDER BY owner_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := []string{}
	for rows.Next() {
		var owner string
		if err := rows.Scan(&owner); err != nil {
			return nil, err
		}
		owners = append(owners, owner)
	}
	return owners, rows.Err()
}

// CheckOwner includes disabled rows. SaveSession repeats this check under lock.
func (s *AccountStore) CheckOwner(ctx context.Context, id string) error {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return ErrOwnership
	}
	var conflict bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tokens WHERE id=? AND owner_id<>0 AND owner_id<>?)", id, s.owner).Scan(&conflict); err != nil {
		return err
	}
	if conflict {
		return ErrOwnership
	}
	return nil
}
