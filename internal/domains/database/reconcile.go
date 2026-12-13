package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/store"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// defaultCommandLimit bounds one PendingCommands page.
const defaultCommandLimit = 20

// pendingCommandRow joins the managed database row with the workspace slug so
// the command can carry the fully qualified namespace input without a second
// query on the hot worker-channel path. Columns are declared flat (no
// embedded record) because raw joined selects are scanned by column name.
type pendingCommandRow struct {
	ID                string     `gorm:"column:id"`
	WorkspaceID       string     `gorm:"column:workspace_id"`
	Name              string     `gorm:"column:name"`
	Engine            string     `gorm:"column:engine"`
	Version           string     `gorm:"column:version"`
	DesiredState      string     `gorm:"column:desired_state"`
	ObservedState     string     `gorm:"column:observed_state"`
	StorageSizeGib    int32      `gorm:"column:storage_size_gib"`
	CpuMillis         int32      `gorm:"column:cpu_millis"`
	MemoryMib         int32      `gorm:"column:memory_mib"`
	Username          string     `gorm:"column:username"`
	DatabaseName      string     `gorm:"column:database_name"`
	EncryptedPassword string     `gorm:"column:encrypted_password"`
	Generation        int64      `gorm:"column:generation"`
	DeleteVolume      bool       `gorm:"column:delete_volume"`
	ClusterNodeUID    string     `gorm:"column:cluster_node_uid"`
	LastObservedAt    *time.Time `gorm:"column:last_observed_at"`
	SpaceSlug         string     `gorm:"column:space_slug"`
}

// PendingCommands returns the desired-state commands for databases assigned
// to nodeID (plus currently unassigned rows, node_id IS NULL) whose observed
// state has not converged. Passwords are decrypted only for running-directed
// actions; STOP and DELETE commands never carry credential material.
func (s *Service) PendingCommands(ctx context.Context, nodeID string, limit int) ([]Command, error) {
	if !store.ValidID(nodeID) {
		return nil, authorization.ErrInvalid
	}
	if limit == 0 {
		limit = defaultCommandLimit
	}
	if limit < 1 || limit > 100 {
		return nil, authorization.ErrInvalid
	}
	var rows []pendingCommandRow
	err := s.DB.WithContext(ctx).
		Table("managed_databases").
		Joins("JOIN workspaces ON workspaces.id = managed_databases.workspace_id").
		Select("managed_databases.*, workspaces.slug AS space_slug").
		Where("managed_databases.node_id = ? OR managed_databases.node_id IS NULL", nodeID).
		Where("(managed_databases.observed_state IN (?, ?, ?) OR managed_databases.desired_state <> managed_databases.observed_state)",
			ObservedPending, ObservedProvisioning, ObservedDeleting).
		Order("managed_databases.id ASC").Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	commands := make([]Command, 0, len(rows))
	for _, row := range rows {
		command := Command{
			WorkspaceID:    row.WorkspaceID,
			DatabaseID:     row.ID,
			SpaceSlug:      row.SpaceSlug,
			Name:           row.Name,
			Engine:         row.Engine,
			Version:        row.Version,
			Generation:     row.Generation,
			StorageSizeGib: row.StorageSizeGib,
			CpuMillis:      row.CpuMillis,
			MemoryMib:      row.MemoryMib,
			Username:       row.Username,
			DatabaseName:   row.DatabaseName,
			DeleteVolume:   row.DeleteVolume,
			ClusterNodeUID: row.ClusterNodeUID,
		}
		switch {
		case row.DesiredState == StateDeleting:
			command.Action = CommandDelete
		case row.DesiredState == StateStopped:
			command.Action = CommandStop
		case row.ObservedState == StateStopped:
			// Start after a stop: converge back to a single running replica.
			command.Action = CommandStart
		case row.LastObservedAt != nil:
			// Restart of a database that already reported an observation: the
			// worker rolls the pod with a fresh restart marker.
			command.Action = CommandRestart
		default:
			// First provisioning; no observation has ever been reported.
			command.Action = CommandApply
		}
		if command.Action == CommandApply || command.Action == CommandStart || command.Action == CommandRestart {
			password, err := s.Box.DecryptField(row.EncryptedPassword, passwordIdentity(row.WorkspaceID, row.Name))
			if err != nil {
				return nil, err
			}
			command.Password = password
			// The marker is stable per generation so re-emitted commands stay
			// idempotent; only a new generation actually rolls the pod.
			command.RestartMarker = fmt.Sprintf("g%d", row.Generation)
		}
		commands = append(commands, command)
	}
	return commands, nil
}

// ApplyObservation records the worker-reported state. Stale observations
// (generation older than the row) are ignored; a Deleted observation for a
// row already desired DELETING removes the row, completing the delete flow.
// The node identity is enforced: only the assigned node may report.
func (s *Service) ApplyObservation(ctx context.Context, nodeID string, obs Observation) error {
	if !store.ValidID(nodeID) || !store.ValidID(obs.DatabaseID) || !store.ValidID(obs.WorkspaceID) || obs.Generation < 1 {
		return authorization.ErrInvalid
	}
	if !obs.Deleted {
		switch obs.State {
		case ObservedProvisioning, ObservedRunning, ObservedStopped, ObservedFailed, ObservedPending, ObservedDeleting:
		default:
			return fmt.Errorf("%w: 未知的状态 %q", authorization.ErrInvalid, obs.State)
		}
	}
	lastError := truncateRunes(obs.ErrorCode, maxObservedErrRunes)
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row databaseRecord
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&row, "id = ? AND workspace_id = ? AND node_id = ?", obs.DatabaseID, obs.WorkspaceID, nodeID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return authorization.ErrNotFound
		}
		if err != nil {
			return err
		}
		if obs.Generation < row.Generation {
			// Stale observation from a superseded generation; drop it.
			return nil
		}
		if row.DesiredState == StateDeleting {
			if !obs.Deleted {
				// The stack is being removed; interim observations of the old
				// state must not resurrect the row.
				return nil
			}
			return tx.Where("id = ? AND workspace_id = ? AND desired_state = ? AND generation <= ?",
				row.ID, obs.WorkspaceID, StateDeleting, obs.Generation).
				Delete(&databaseRecord{}).Error
		}
		updates := map[string]any{
			"observed_state":   obs.State,
			"last_error":       lastError,
			"last_observed_at": time.Now().UTC(),
		}
		if obs.ServiceHost != "" {
			updates["service_host"] = obs.ServiceHost
		}
		if obs.ServicePort >= portMin && obs.ServicePort <= portMax {
			updates["service_port"] = obs.ServicePort
		}
		return tx.Model(&databaseRecord{}).Where("id = ? AND workspace_id = ?", row.ID, row.WorkspaceID).Updates(updates).Error
	})
}

// truncateRunes bounds a worker-supplied string to the column length limit
// (CHECK constraints count characters, not bytes).
func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
