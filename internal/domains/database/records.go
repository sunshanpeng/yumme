package database

import "time"

// databaseRecord maps the managed_databases table (migrations
// 02_v0_2_0_core_features.sql). The record stays module-internal: only the
// credential-free Database view crosses the package boundary.
type databaseRecord struct {
	ID             string `gorm:"column:id;primaryKey;autoIncrement"`
	WorkspaceID    string `gorm:"column:workspace_id"`
	Name           string `gorm:"column:name"`
	Engine         string `gorm:"column:engine"`
	Version        string `gorm:"column:version"`
	DesiredState   string `gorm:"column:desired_state"`
	ObservedState  string `gorm:"column:observed_state"`
	StorageSizeGib int32  `gorm:"column:storage_size_gib"`
	CpuMillis      int32  `gorm:"column:cpu_millis"`
	MemoryMib      int32  `gorm:"column:memory_mib"`
	Username       string `gorm:"column:username"`
	DatabaseName   string `gorm:"column:database_name"`
	// EncryptedPassword is ENC(v1.…) ciphertext; the AAD identity binds it to
	// workspace ID + name so ciphertext can never be replayed across databases.
	EncryptedPassword string     `gorm:"column:encrypted_password"`
	ServiceHost       string     `gorm:"column:service_host"`
	ServicePort       int32      `gorm:"column:service_port"`
	NodeID            *string    `gorm:"column:node_id"`
	WorkerID          string     `gorm:"column:worker_id"`
	ClusterNodeUID    string     `gorm:"column:cluster_node_uid"`
	Generation        int64      `gorm:"column:generation"`
	DeleteVolume      bool       `gorm:"column:delete_volume"`
	LastError         string     `gorm:"column:last_error"`
	LastObservedAt    *time.Time `gorm:"column:last_observed_at"`
	CreatedAt         time.Time  `gorm:"column:created_at"`
	UpdatedAt         time.Time  `gorm:"column:updated_at"`
	CreatedBy         string     `gorm:"column:created_by;default:null"`
	UpdatedBy         string     `gorm:"column:updated_by;default:null"`
}

func (databaseRecord) TableName() string { return "managed_databases" }

// passwordIdentity is the SecretBox AAD identity for the credential of one
// database. It binds the ciphertext to (workspace, database name) so a stolen
// ciphertext cannot be decrypted in another row's context.
func passwordIdentity(workspaceID, name string) string {
	return "managed-database:" + workspaceID + ":" + name
}

// view projects a record into the credential-free API view.
func view(row databaseRecord) Database {
	return Database{
		ID:            row.ID,
		WorkspaceID:   row.WorkspaceID,
		Name:          row.Name,
		Engine:        row.Engine,
		Version:       row.Version,
		DesiredState:  row.DesiredState,
		ObservedState: row.ObservedState,
		StorageSize:   row.StorageSizeGib,
		CPUMillis:     row.CpuMillis,
		MemoryMib:     row.MemoryMib,
		Username:      row.Username,
		DatabaseName:  row.DatabaseName,
		ServiceHost:   row.ServiceHost,
		ServicePort:   row.ServicePort,
		Generation:    row.Generation,
		LastError:     row.LastError,
		LastObserved:  row.LastObservedAt,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}
}
