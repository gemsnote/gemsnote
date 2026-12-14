package mcp

import (
	"context"

	"github.com/lib/pq"
)

// DiscoveryFailures returns the requested endpoints whose latest completed
// verification failed within the last seven days.
func (s Store) DiscoveryFailures(ctx context.Context, endpoints []string) (map[string]bool, error) {
	failed := make(map[string]bool)
	if len(endpoints) == 0 {
		return failed, nil
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT endpoint FROM mcp_discovery_checks
		WHERE endpoint = ANY($1::text[]) AND access = ''
		  AND checked_at > now() - interval '168 hours'`, pq.Array(endpoints))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var endpoint string
		if err := rows.Scan(&endpoint); err != nil {
			return nil, err
		}
		failed[endpoint] = true
	}
	return failed, rows.Err()
}

// SaveDiscoveryCheck stores the latest outcome per normalized endpoint.
func (s Store) SaveDiscoveryCheck(ctx context.Context, endpoint string, result DiscoveryResult) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO mcp_discovery_checks(endpoint, checked_at, access)
		VALUES ($1, $2, $3)
		ON CONFLICT (endpoint) DO UPDATE SET
		  checked_at = EXCLUDED.checked_at, access = EXCLUDED.access
		WHERE mcp_discovery_checks.checked_at <= EXCLUDED.checked_at`,
		endpoint, result.CheckedAt, result.Access)
	return err
}
