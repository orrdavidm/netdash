package store

import (
	"context"
	"fmt"
)

// LANMachineOS returns what each machine on the local network that Bield logs
// in to runs, by its ID, as an admin said.
func (s *Store) LANMachineOS(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT device_id, os FROM lan_machines")
	if err != nil {
		return nil, fmt.Errorf("read the local network's machines: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var id, os string
		if err := rows.Scan(&id, &os); err != nil {
			return nil, fmt.Errorf("read the local network's machines: %w", err)
		}
		out[id] = os
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the local network's machines: %w", err)
	}
	return out, nil
}

// SetLANMachineOS saves what a machine on the local network runs, or with an
// os of "", forgets it.
func (s *Store) SetLANMachineOS(ctx context.Context, deviceID, os string) error {
	query, args := "DELETE FROM lan_machines WHERE device_id = ?", []any{deviceID}
	if os != "" {
		query = "INSERT INTO lan_machines (device_id, os) VALUES (?, ?) ON CONFLICT (device_id) DO UPDATE SET os = excluded.os"
		args = append(args, os)
	}
	if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("save what a machine on the local network runs: %w", err)
	}
	return nil
}
