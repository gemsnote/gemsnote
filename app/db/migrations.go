package db

import (
	"fmt"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/mcp"
)

type migration struct {
	id string
	up func(Database) error
}

// Migrations run in declaration order and have stable IDs independent of the
// application release. Keep the existing numeric IDs (including 1.2.0/1.3.0)
// so databases already containing them remain usable with release 1.1.0.
// New migrations use descriptive IDs; no release bump is needed for a schema change.
var migrations = []migration{
	{id: "1.0.0", up: func(Database) error { return nil }},
	{id: "1.1.0", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(`ALTER TABLE files
				ADD COLUMN IF NOT EXISTS upload_state TEXT NOT NULL DEFAULT '',
				ADD COLUMN IF NOT EXISTS upload_note_id CHAR(24),
				ADD COLUMN IF NOT EXISTS upload_digest TEXT NOT NULL DEFAULT '',
				ADD COLUMN IF NOT EXISTS upload_key TEXT NOT NULL DEFAULT ''`)
			if err != nil {
				return err
			}
			_, err = postgres.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_files_upload_key ON files(upload_key) WHERE upload_key <> ''`)
			return err
		}

		return nil
	}},
	{id: "1.2.0", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(`ALTER TABLE users ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT ''`)
			return err
		}
		return nil
	}},
	{id: "1.3.0", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(`ALTER TABLE users ADD COLUMN IF NOT EXISTS flag TEXT NOT NULL DEFAULT 'A' CHECK (flag IN ('A','D'))`)
			return err
		}

		return nil
	}},
	{id: "shared-note-placements", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(`CREATE TABLE IF NOT EXISTS shared_note_placements (
                user_id CHAR(24) NOT NULL, note_id CHAR(24) NOT NULL,
                notebook_id CHAR(24) NOT NULL, PRIMARY KEY(user_id,note_id))`)
			return err
		}
		return nil
	}},
	{id: "ai-profiles", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.Schema)
			return err
		}
		return nil // AI is enabled only when its transactional PostgreSQL store is available.
	}},
	{id: "ai-tasks", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.TaskSchema)
			return err
		}
		return nil
	}},
	{id: "ai-client-sessions", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.ClientSessionSchema)
			return err
		}
		return nil
	}},
	{id: "ai-event-cleanup", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.EventCleanupSchema)
			return err
		}
		return nil
	}},
	{id: "ai-context-scope", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.ScopeSchema)
			return err
		}
		return nil
	}},
	{id: "ai-transfers", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.TransferSchema)
			return err
		}
		return nil
	}},
	{id: "ai-transfer-files", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.CopyFileSchema)
			return err
		}
		return nil
	}},
	{id: "ai-transfer-access", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.AccessSchema)
			return err
		}
		return nil
	}},
	{id: "ai-note-media-policy", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(`ALTER TABLE notes ADD COLUMN IF NOT EXISTS block_external_media BOOLEAN NOT NULL DEFAULT false`)
			return err
		}
		return nil
	}},
	{id: "ai-session-handoffs", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.HandoffSchema)
			return err
		}
		return nil
	}},
	{id: "private-notes-and-notebooks", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(`ALTER TABLE notebooks ADD COLUMN IF NOT EXISTS is_private BOOLEAN NOT NULL DEFAULT false;
				ALTER TABLE notes ADD COLUMN IF NOT EXISTS is_private BOOLEAN NOT NULL DEFAULT false`)
			return err
		}
		return nil
	}},
	{id: "mcp-services-and-calls", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(mcp.Schema)
			return err
		}
		return nil
	}},
	{id: "mcp-service-controls", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(mcp.ServiceControlSchema)
			return err
		}
		return nil
	}},
	{id: "ai-profile-request-limits", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(ai.ProfileLimitsSchema)
			return err
		}
		return nil
	}},
	{id: "mcp-tested-activation", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec("UPDATE mcp_services SET enabled=false WHERE last_check_status<>'connected'")
			return err
		}
		return nil
	}},
	{id: "shared-copy-sources", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(SharedCopySchema)
			return err
		}
		return nil
	}},
	{id: "shared-notebook-copy-jobs", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(NotebookCopyJobSchema)
			return err
		}
		return nil
	}},
	{id: "shared-notebook-copy-cancel", up: func(database Database) error {
		if p, ok := database.(*PostgresDatabase); ok {
			_, err := p.db.Exec(`ALTER TABLE shared_notebook_copy_jobs ADD COLUMN IF NOT EXISTS cancel_requested BOOLEAN NOT NULL DEFAULT FALSE, ADD COLUMN IF NOT EXISTS cancelled BOOLEAN NOT NULL DEFAULT FALSE`)
			return err
		}
		return nil
	}},
	{id: "sessions-lookup-index", up: func(database Database) error {
		if p, ok := database.(*PostgresDatabase); ok {
			// Serialize writes while collapsing duplicates left by the old
			// read-then-insert path and building the unique index.
			tx, err := p.db.Begin()
			if err != nil {
				return err
			}
			defer tx.Rollback()
			_, err = tx.Exec(`LOCK TABLE sessions IN SHARE ROW EXCLUSIVE MODE;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'legacy';
DELETE FROM sessions WHERE id IN (
	SELECT id FROM (
		SELECT id, row_number() OVER (PARTITION BY session_id
			ORDER BY (user_id <> '') DESC, updated_time DESC, id DESC) AS rank
		FROM sessions
	) AS ranked WHERE rank > 1
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_sessions_session_id ON sessions(session_id);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_kind_created ON sessions(kind, created_time);
CREATE INDEX IF NOT EXISTS idx_sessions_kind_updated ON sessions(kind, updated_time);
CREATE INDEX IF NOT EXISTS idx_attachs_note ON attachs(note_id);
CREATE INDEX IF NOT EXISTS idx_note_images_note ON note_images(note_id);
CREATE INDEX IF NOT EXISTS idx_note_images_image ON note_images(image_id);
CREATE INDEX IF NOT EXISTS idx_tokens_token ON tokens(token);`)
			if err != nil {
				return err
			}
			return tx.Commit()
		}
		return nil
	}},
	{id: "ai-profile-proxy", up: func(database Database) error {
		if p, ok := database.(*PostgresDatabase); ok {
			_, err := p.db.Exec(ai.ProfileProxySchema)
			return err
		}
		return nil
	}},
	{id: "mcp-discovery-checks", up: func(database Database) error {
		if postgres, ok := database.(*PostgresDatabase); ok {
			_, err := postgres.db.Exec(mcp.DiscoveryCheckSchema)
			return err
		}
		return nil
	}},
}

func migrate(database Database) error {
	appliedIDs, err := database.AppliedMigrations()
	if err != nil {
		return fmt.Errorf("read database migrations: %w", err)
	}
	supported := make(map[string]bool, len(migrations))
	for _, item := range migrations {
		if item.id == "" || supported[item.id] {
			return fmt.Errorf("invalid or duplicate migration ID %q", item.id)
		}
		supported[item.id] = true
	}
	applied := make(map[string]bool, len(appliedIDs))
	for _, id := range appliedIDs {
		if !supported[id] {
			return fmt.Errorf("database migration %s is not supported by this application", id)
		}
		applied[id] = true
	}
	for _, item := range migrations {
		if applied[item.id] {
			continue
		}
		if err := item.up(database); err != nil {
			return fmt.Errorf("apply database migration %s: %w", item.id, err)
		}
		if err := database.RecordMigration(item.id); err != nil {
			return fmt.Errorf("record database migration %s: %w", item.id, err)
		}
	}
	return nil
}
