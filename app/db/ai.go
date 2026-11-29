package db

import (
	"github.com/gemsnote/gemsnote/internal/ai"
)

// AIProfiles binds the agent repository to the configured transactional store.
// MongoDB remains usable for notes but does not advertise AI capabilities.
func AIProfiles(keys ai.Keyring, policy ai.OutboundPolicy) (ai.Profiles, bool) {
	postgres, ok := globalDatabase.(*PostgresDatabase)
	if !ok || postgres.db == nil {
		return ai.Profiles{}, false
	}
	return ai.Profiles{DB: postgres.db, Keys: keys, Policy: policy}, true
}

// Cleanup does not need model credentials and must continue when AI is
// disabled or a user/profile has been removed.
func AICleanupTasks() (ai.Tasks, bool) {
	postgres, ok := globalDatabase.(*PostgresDatabase)
	if !ok || postgres.db == nil {
		return ai.Tasks{}, false
	}
	return ai.Tasks{DB: postgres.db}, true
}
