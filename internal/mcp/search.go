package mcp

import (
	"context"
	"gopkg.in/mgo.v2/bson"
	"sort"
	"strings"
)

func (s Store) AdminDetails(ctx context.Context, id string) (Service, []Tool, error) {
	r, err := s.get(ctx, id)
	return r.Service, r.catalog, err
}

func (s Store) Search(ctx context.Context, owner string, ids []string, query string, offset, limit int, refresh bool, reserve Admission) ([]Tool, int, error) {
	if len(ids) > 20 || offset < 0 || limit < 1 || limit > 20 {
		return nil, 0, ErrInvalid
	}
	if len(ids) == 0 {
		connections, err := s.List(ctx, owner)
		if err != nil {
			return nil, 0, err
		}
		for _, c := range connections {
			if c.Enabled {
				ids = append(ids, c.Service.ID)
			}
		}
	}
	all := make([]Tool, 0)
	seen := map[string]bool{}
	query = strings.ToLower(query)
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var release func()
		if refresh {
			if reserve == nil {
				return nil, 0, ErrUnavailable
			}
			var err error
			release, err = reserve(ctx, owner, id, bson.NewObjectId().Hex())
			if err != nil {
				return nil, 0, err
			}
		}
		tools, err := s.Tools(ctx, owner, id, refresh)
		if release != nil {
			release()
		}
		if err != nil {
			return nil, 0, err
		}
		for _, t := range tools {
			if query == "" || strings.Contains(strings.ToLower(t.Name+" "+t.Description+" "+t.ServiceName), query) {
				all = append(all, t)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].ServiceID != all[j].ServiceID {
			return all[i].ServiceID < all[j].ServiceID
		}
		return all[i].Name < all[j].Name
	})
	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}
