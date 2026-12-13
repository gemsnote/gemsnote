package db

import (
	"github.com/gemsnote/gemsnote/app/version"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/mcp"
	"github.com/revel/revel"
)

func MCPStore(keys ai.Keyring) (mcp.Store, bool) {
	postgres, ok := globalDatabase.(*PostgresDatabase)
	if !ok || postgres.db == nil {
		return mcp.Store{}, false
	}
	remote := mcp.HTTPRemote{
		Version:      version.Current,
		AllowPrivate: revel.Config != nil && revel.Config.BoolDefault("mcp.allow.private", false),
	}
	return mcp.Store{DB: postgres.db, Keys: keys, ClientVersion: version.Current, Remote: remote}, true
}
