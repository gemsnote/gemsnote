package db

import (
	"github.com/gemsnote/gemsnote/app/version"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/mcp"
)

func MCPStore(keys ai.Keyring) (mcp.Store, bool) {
	postgres, ok := globalDatabase.(*PostgresDatabase)
	if !ok || postgres.db == nil {
		return mcp.Store{}, false
	}
	return mcp.Store{DB: postgres.db, Keys: keys, ClientVersion: version.Current}, true
}
