// Package database implements workspace-scoped one-click managed databases
// (POSTGRES / REDIS / MYSQL) as desired-state records reconciled on the user
// node by the worker through the certificate-authenticated worker channel.
//
// Security invariants:
//   - The password is generated cryptographically random, encrypted with the
//     control-plane SecretBox (AAD bound to workspace ID + name) and only ever
//     leaves the control plane inside PendingCommands payloads for the node the
//     database is assigned to, or through the audited RevealCredentials call.
//   - Reads never return credential material; RevealCredentials requires
//     workspace admin and is always audited without plaintext.
//   - State changes and deletes are workspace-admin operations recorded in the
//     audit trail; the worker channel reconciles the desired state but can
//     never change it.
package database

import (
	"time"
)

// Desired states stored in managed_databases.desired_state.
const (
	StateRunning  = "RUNNING"
	StateStopped  = "STOPPED"
	StateDeleting = "DELETING"
)

// Observed states stored in managed_databases.observed_state. They are written
// by the control plane (PENDING/PROVISIONING/DELETING transitions) and by the
// worker observation channel (RUNNING/STOPPED/FAILED).
const (
	ObservedPending      = "PENDING"
	ObservedProvisioning = "PROVISIONING"
	ObservedRunning      = "RUNNING"
	ObservedStopped      = "STOPPED"
	ObservedFailed       = "FAILED"
	ObservedDeleting     = "DELETING"
)

// ChangeState actions requested by workspace admins.
const (
	ActionStart   = "START"
	ActionStop    = "STOP"
	ActionRestart = "RESTART"
)

// Desired-state command actions delivered to the worker. APPLY / START /
// RESTART converge the stack to a running single replica; the difference is
// only the restart marker annotation. STOP scales the deployment to zero
// while preserving the data volume; DELETE removes the stack and optionally
// the volume.
const (
	CommandApply   = "APPLY"
	CommandStart   = "START"
	CommandStop    = "STOP"
	CommandRestart = "RESTART"
	CommandDelete  = "DELETE"
)

// Engines supported by one-click managed databases.
const (
	EnginePostgres = "POSTGRES"
	EngineRedis    = "REDIS"
	EngineMySQL    = "MYSQL"
)

// Audit actions recorded alongside the same transaction as the business write.
const (
	auditCreate           = "database.create"
	auditRevealCredential = "database.reveal_credentials"
	auditStart            = "database.start"
	auditStop             = "database.stop"
	auditRestart          = "database.restart"
	auditDelete           = "database.delete"
)

// Resource limits mirror the managed_databases CHECK constraints.
const (
	storageMinGib = 1
	storageMaxGib = 100
	cpuMinMillis  = 100
	cpuMaxMillis  = 8000
	memMinMib     = 128
	memMaxMib     = 16384
	portMin       = 1
	portMax       = 65535
)

// passwordLength is the generated credential length. The alphabet is
// alphanumeric so the password is safe inside connection URLs without
// percent-encoding.
const passwordLength = 24

// EngineSpec captures the safe defaults of one supported engine. Versions and
// images are pinned by default; the caller may override the version with a
// validated tag, but never the image repository or the service port.
type EngineSpec struct {
	// Image is the fully qualified image repository; the version tag is appended.
	Image string
	// DefaultVersion is used when the caller does not pin a version.
	DefaultVersion string
	// Port is the in-cluster service port. It is fixed per engine so the
	// worker provisioner and the control plane agree without an extra column.
	Port int32
	// Username / DatabaseName are the safe defaults for engines that need them.
	Username     string
	DatabaseName string
	// DefaultMemoryMib is applied when the caller leaves memory unspecified.
	// MySQL needs a larger floor than the generic 256 MiB default.
	DefaultMemoryMib int32
}

// engineSpecs is the single source of truth for engine defaults. The storage
// and CPU defaults are shared (2 GiB / 250m) and stay in validateInput.
var engineSpecs = map[string]EngineSpec{
	EnginePostgres: {
		Image:            "docker.io/library/postgres",
		DefaultVersion:   "18-alpine",
		Port:             5432,
		Username:         "yumme",
		DatabaseName:     "app",
		DefaultMemoryMib: 256,
	},
	EngineRedis: {
		Image:            "docker.io/library/redis",
		DefaultVersion:   "8-alpine",
		Port:             6379,
		Username:         "",
		DatabaseName:     "",
		DefaultMemoryMib: 256,
	},
	EngineMySQL: {
		Image:            "docker.io/library/mysql",
		DefaultVersion:   "8.4",
		Port:             3306,
		Username:         "yumme",
		DatabaseName:     "app",
		DefaultMemoryMib: 512,
	},
}

// engineSpec resolves and validates the engine name.
func engineSpec(engine string) (EngineSpec, bool) {
	spec, ok := engineSpecs[engine]
	return spec, ok
}

// CreateInput is the caller-supplied creation payload. Zero-valued numeric
// fields fall back to the engine-safe defaults; Version and DatabaseName fall
// back to the engine defaults when empty. There is intentionally no username
// input: usernames are fixed per engine so provisioning stays one-click.
type CreateInput struct {
	Name           string
	Engine         string
	Version        string
	StorageSizeGib int32
	CpuMillis      int32
	MemoryMib      int32
	DatabaseName   string
}

// Database is the credential-free view returned by reads. It intentionally
// carries no encrypted or plaintext password material.
type Database struct {
	ID            string
	WorkspaceID   string
	Name          string
	Engine        string
	Version       string
	DesiredState  string
	ObservedState string
	StorageSize   int32
	CPUMillis     int32
	MemoryMib     int32
	Username      string
	DatabaseName  string
	ServiceHost   string
	ServicePort   int32
	Generation    int64
	LastError     string
	LastObserved  *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Credentials is the reveal result. ConnectionURL is preformatted per engine
// so clients can copy-paste it directly.
type Credentials struct {
	Username      string
	Password      string
	DatabaseName  string
	Host          string
	Port          int32
	ConnectionURL string
}

// Command is the desired-state payload delivered to the node worker. It
// mirrors platformv1.WorkerDatabaseCommand so the gateway layer is a plain
// field mapping. Password is only populated for running-directed actions
// (APPLY / START / RESTART); STOP and DELETE never receive credentials.
type Command struct {
	WorkspaceID    string
	DatabaseID     string
	SpaceSlug      string
	Name           string
	Engine         string
	Version        string
	Action         string
	Generation     int64
	StorageSizeGib int32
	CpuMillis      int32
	MemoryMib      int32
	Username       string
	DatabaseName   string
	Password       []byte
	DeleteVolume   bool
	ClusterNodeUID string
	RestartMarker  string
}

// Observation is the worker-reported state. It mirrors
// platformv1.WorkerDatabaseObservation. Deleted=true reports that the stack
// (and volume when requested) is gone, completing the delete flow.
type Observation struct {
	WorkspaceID        string
	DatabaseID         string
	Generation         int64
	State              string
	ServiceHost        string
	ServicePort        int32
	ErrorCode          string
	Deleted            bool
	CollectedUnixMilli int64
}
