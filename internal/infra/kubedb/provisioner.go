// Package kubedb is the worker-side Kubernetes provisioner for one-click
// managed databases. It materializes the desired state of a
// platformv1.WorkerDatabaseCommand (Secret + PVC + ClusterIP Service +
// single-replica Deployment) inside the workspace runtime namespace
// prod-<space_slug> and reports back a WorkerDatabaseObservation.
//
// Ownership invariants:
//   - Every managed resource carries the strict ownership labels
//     (yumme.dev/managed-by=yumme, yumme.dev/resource-kind=managed-database,
//     yumme.dev/workspace, yumme.dev/database); existing objects with
//     mismatching labels are never mutated or deleted.
//   - System namespaces (kube-system, yumme-system) are never touched.
//   - Official engine images are run unhardened on purpose: their entrypoints
//     rely on root + gosu to initialize the data directory and drop
//     privileges, and forcing runAsNonRoot / no-new-privs breaks them.
package kubedb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"

	platformv1 "github.com/sunshanpeng/yumme/gen/go/platform/v1"
)

// Ownership labels follow the platform label conventions (internal/infra/kube).
// managed-by=yumme distinguishes control-plane-desired database stacks from
// worker-created application resources (managed-by=worker).
const (
	LabelManaged       = "yumme.dev/managed-by"
	LabelResourceKind  = "yumme.dev/resource-kind"
	LabelWorkspace     = "yumme.dev/workspace"
	LabelDatabase      = "yumme.dev/database"
	LabelRestartedAt   = "yumme.dev/restarted-at"
	managedByValue     = "yumme"
	resourceKindValue  = "managed-database"
	dataVolumeName     = "data"
	secretPasswordKey  = "password"
	secretUsernameKey  = "username"
	secretDatabaseKey  = "database"
	envProd            = "prod"
	systemNamespace    = "kube-system"
	platformNamespace  = "yumme-system"
	initialDelayProbe  = 5
	periodProbeSeconds = 10
	failureThreshold   = 12
)

// Desired-state command actions (mirrors internal/domains/database).
const (
	ActionApply   = "APPLY"
	ActionStart   = "START"
	ActionStop    = "STOP"
	ActionRestart = "RESTART"
	ActionDelete  = "DELETE"
)

var (
	ErrInvalid   = errors.New("托管数据库执行参数无效")
	ErrOwnership = errors.New("Kubernetes资源身份不匹配，拒绝接管")
)

// versionPattern constrains the image tag charset.
var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// engineSpec describes one supported engine: image repository, in-cluster
// service port and data directory mount path.
type engineSpec struct {
	image     string
	port      int32
	mountPath string
}

func engineSpecFor(engine string) (engineSpec, error) {
	switch engine {
	case "POSTGRES":
		return engineSpec{image: "docker.io/library/postgres", port: 5432, mountPath: "/var/lib/postgresql/data"}, nil
	case "REDIS":
		return engineSpec{image: "docker.io/library/redis", port: 6379, mountPath: "/data"}, nil
	case "MYSQL":
		return engineSpec{image: "docker.io/library/mysql", port: 3306, mountPath: "/var/lib/mysql"}, nil
	}
	return engineSpec{}, fmt.Errorf("%w: 引擎只支持 POSTGRES、REDIS、MYSQL", ErrInvalid)
}

// Config carries node-install-derived options. StorageClass names the storage
// class for the data PVC (empty means the cluster default). ClusterMode marks
// a cluster-level worker; database pods are scheduler-placed in both modes,
// so it currently only documents the worker topology.
type Config struct {
	StorageClass string
	ClusterMode  bool
}

// Provisioner applies managed-database desired state through a typed
// Kubernetes client. It never reads kubeconfig or the host filesystem.
type Provisioner struct {
	client kubernetes.Interface
	config Config
}

// NewProvisioner requires an explicit client; there is no implicit default.
func NewProvisioner(client kubernetes.Interface, config Config) (*Provisioner, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: client必填", ErrInvalid)
	}
	return &Provisioner{client: client, config: config}, nil
}

func ptr[T any](value T) *T { return &value }

// namespaceFor derives the runtime namespace from the workspace space slug.
func namespaceFor(spaceSlug string) string {
	return envProd + "-" + spaceSlug
}

// stackNames derives every resource name of a database stack.
type stackNames struct {
	namespace   string
	workload    string
	service     string
	authSecret  string
	dataVolume  string
	serviceHost string
}

func stackNamesFor(cmd *platformv1.WorkerDatabaseCommand) stackNames {
	namespace := namespaceFor(cmd.SpaceSlug)
	return stackNames{
		namespace:   namespace,
		workload:    "db-" + cmd.Name,
		service:     "db-" + cmd.Name,
		authSecret:  "db-" + cmd.Name + "-auth",
		dataVolume:  "db-" + cmd.Name + "-data",
		serviceHost: fmt.Sprintf("db-%s.%s.svc.cluster.local", cmd.Name, namespace),
	}
}

// ownershipLabels are the identity labels every managed resource must carry.
func ownershipLabels(cmd *platformv1.WorkerDatabaseCommand) map[string]string {
	return map[string]string{
		LabelManaged:      managedByValue,
		LabelResourceKind: resourceKindValue,
		LabelWorkspace:    cmd.WorkspaceId,
		LabelDatabase:     cmd.DatabaseId,
	}
}

// verifyOwnership refuses to mutate objects whose identity labels do not
// match the command (extra labels are tolerated, expected keys must match).
func verifyOwnership(meta metav1.Object, expected map[string]string) error {
	labels := meta.GetLabels()
	for key, value := range expected {
		if labels[key] != value {
			return fmt.Errorf("%w: %s/%s", ErrOwnership, meta.GetNamespace(), meta.GetName())
		}
	}
	return nil
}

// validateCommand enforces the same ranges as the control plane. It runs for
// every action so malformed commands fail closed on the worker as well.
func validateCommand(cmd *platformv1.WorkerDatabaseCommand) (engineSpec, error) {
	if cmd == nil {
		return engineSpec{}, fmt.Errorf("%w: 命令为空", ErrInvalid)
	}
	if len(validation.IsDNS1123Label(cmd.SpaceSlug)) != 0 {
		return engineSpec{}, fmt.Errorf("%w: space_slug", ErrInvalid)
	}
	if len(validation.IsDNS1123Label(cmd.Name)) != 0 {
		return engineSpec{}, fmt.Errorf("%w: name", ErrInvalid)
	}
	if cmd.WorkspaceId == "" || len(validation.IsValidLabelValue(cmd.WorkspaceId)) != 0 {
		return engineSpec{}, fmt.Errorf("%w: workspace_id", ErrInvalid)
	}
	if cmd.DatabaseId == "" || len(validation.IsValidLabelValue(cmd.DatabaseId)) != 0 {
		return engineSpec{}, fmt.Errorf("%w: database_id", ErrInvalid)
	}
	if cmd.Generation < 1 {
		return engineSpec{}, fmt.Errorf("%w: generation", ErrInvalid)
	}
	if !versionPattern.MatchString(cmd.Version) {
		return engineSpec{}, fmt.Errorf("%w: version", ErrInvalid)
	}
	if len(cmd.Username) > 64 || len(cmd.DatabaseName) > 64 {
		return engineSpec{}, fmt.Errorf("%w: username/database_name长度", ErrInvalid)
	}
	if cmd.StorageSizeGib < 1 || cmd.StorageSizeGib > 100 {
		return engineSpec{}, fmt.Errorf("%w: storage_size_gib", ErrInvalid)
	}
	if cmd.CpuMillis < 100 || cmd.CpuMillis > 8000 {
		return engineSpec{}, fmt.Errorf("%w: cpu_millis", ErrInvalid)
	}
	if cmd.MemoryMib < 128 || cmd.MemoryMib > 16384 {
		return engineSpec{}, fmt.Errorf("%w: memory_mib", ErrInvalid)
	}
	switch cmd.Action {
	case ActionApply, ActionStart, ActionStop, ActionRestart, ActionDelete:
	default:
		return engineSpec{}, fmt.Errorf("%w: action", ErrInvalid)
	}
	// Defense in depth: the derived namespace is always prod-<slug>, but the
	// system namespaces are refused unconditionally.
	ns := namespaceFor(cmd.SpaceSlug)
	if ns == systemNamespace || ns == platformNamespace {
		return engineSpec{}, fmt.Errorf("%w: 系统命名空间禁止使用", ErrInvalid)
	}
	return engineSpecFor(cmd.Engine)
}

// Apply reconciles one desired-state command and returns the observation.
func (p *Provisioner) Apply(ctx context.Context, cmd *platformv1.WorkerDatabaseCommand) (*platformv1.WorkerDatabaseObservation, error) {
	spec, err := validateCommand(cmd)
	if err != nil {
		return nil, err
	}
	names := stackNamesFor(cmd)
	labels := ownershipLabels(cmd)
	switch cmd.Action {
	case ActionDelete:
		return p.deleteStack(ctx, cmd, names, labels)
	case ActionStop:
		return p.stopStack(ctx, cmd, names, labels, spec)
	default:
		return p.applyStack(ctx, cmd, names, labels, spec)
	}
}

// observation builds a healthy observation for running-directed and stop
// commands.
func observation(cmd *platformv1.WorkerDatabaseCommand, names stackNames, spec engineSpec, state string) *platformv1.WorkerDatabaseObservation {
	return &platformv1.WorkerDatabaseObservation{
		WorkspaceId:        cmd.WorkspaceId,
		DatabaseId:         cmd.DatabaseId,
		Generation:         cmd.Generation,
		State:              state,
		ServiceHost:        names.serviceHost,
		ServicePort:        spec.port,
		CollectedUnixMilli: time.Now().UnixMilli(),
	}
}

// ensureNamespace creates prod-<slug> with platform ownership labels when
// missing; an existing namespace (typically bootstrapped for applications) is
// left untouched. kube-system / yumme-system are refused before any call.
func (p *Provisioner) ensureNamespace(ctx context.Context, name, workspaceID string) error {
	if name == systemNamespace || name == platformNamespace {
		return fmt.Errorf("%w: 系统命名空间禁止使用", ErrInvalid)
	}
	_, err := p.client.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	// Match kube.Adapter.BootstrapRuntimeNamespace labels so a workspace that
	// creates a managed database before its first app stays compatible with
	// application runtime namespace ownership checks.
	_, err = p.client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				LabelManaged:     "worker",
				LabelWorkspace:   workspaceID,
				"yumme.dev/env":  envProd,
				"yumme.dev/role": "runtime",
			},
		},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

// upsertSecret converges the auth Secret. stringData is avoided in favor of
// explicit Data so behavior is identical against the real API server and the
// fake clientset used in tests.
func (p *Provisioner) upsertSecret(ctx context.Context, cmd *platformv1.WorkerDatabaseCommand, names stackNames, labels map[string]string) error {
	desired := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: names.authSecret, Namespace: names.namespace, Labels: labels},
		Data: map[string][]byte{
			secretUsernameKey: []byte(cmd.Username),
			secretPasswordKey: []byte(cmd.Password),
			secretDatabaseKey: []byte(cmd.DatabaseName),
		},
	}
	existing, err := p.client.CoreV1().Secrets(names.namespace).Get(ctx, names.authSecret, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		if _, err := p.client.CoreV1().Secrets(names.namespace).Create(ctx, desired, metav1.CreateOptions{}); err == nil {
			return nil
		} else if !apierrors.IsAlreadyExists(err) {
			return err
		}
		// Lost a create race: re-read and fall through to the ownership check.
		if existing, err = p.client.CoreV1().Secrets(names.namespace).Get(ctx, names.authSecret, metav1.GetOptions{}); err != nil {
			return err
		}
	}
	if err := verifyOwnership(existing, labels); err != nil {
		return err
	}
	if secretDataEqual(existing.Data, desired.Data) {
		return nil
	}
	// Recreate owned Secret when credentials change so the cluster-level worker
	// does not require cluster-wide secrets update permission.
	if err := p.client.CoreV1().Secrets(names.namespace).Delete(ctx, names.authSecret, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	_, err = p.client.CoreV1().Secrets(names.namespace).Create(ctx, desired, metav1.CreateOptions{})
	return err
}

func secretDataEqual(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		bv, ok := b[k]
		if !ok || !bytes.Equal(v, bv) {
			return false
		}
	}
	return true
}

// upsertPersistentVolumeClaim creates the data PVC when missing. Size
// expansion is left to the storage layer; an existing PVC is only ownership
// checked, never rewritten (spec is immutable without online expansion).
func (p *Provisioner) upsertPersistentVolumeClaim(ctx context.Context, cmd *platformv1.WorkerDatabaseCommand, names stackNames, labels map[string]string) error {
	size := resource.MustParse(strconv.FormatInt(int64(cmd.StorageSizeGib), 10) + "Gi")
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: names.dataVolume, Namespace: names.namespace, Labels: labels},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}},
		},
	}
	if p.config.StorageClass != "" {
		claim.Spec.StorageClassName = ptr(p.config.StorageClass)
	}
	existing, err := p.client.CoreV1().PersistentVolumeClaims(names.namespace).Get(ctx, names.dataVolume, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		if _, err := p.client.CoreV1().PersistentVolumeClaims(names.namespace).Create(ctx, claim, metav1.CreateOptions{}); err == nil {
			return nil
		} else if !apierrors.IsAlreadyExists(err) {
			return err
		}
		// Lost a create race: re-read and fall through to the ownership check.
		if existing, err = p.client.CoreV1().PersistentVolumeClaims(names.namespace).Get(ctx, names.dataVolume, metav1.GetOptions{}); err != nil {
			return err
		}
	}
	return verifyOwnership(existing, labels)
}

// upsertService converges the ClusterIP Service. clusterIP is preserved from
// the existing object because the field is immutable on update.
func (p *Provisioner) upsertService(ctx context.Context, cmd *platformv1.WorkerDatabaseCommand, names stackNames, labels map[string]string, port int32) error {
	desired := func(clusterIP string) *corev1.Service {
		return &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: names.service, Namespace: names.namespace, Labels: labels},
			Spec: corev1.ServiceSpec{
				ClusterIP: clusterIP,
				Type:      corev1.ServiceTypeClusterIP,
				Selector:  labels,
				Ports: []corev1.ServicePort{{
					Name:       "tcp",
					Port:       port,
					TargetPort: intstr.FromInt32(port),
					Protocol:   corev1.ProtocolTCP,
				}},
			},
		}
	}
	existing, err := p.client.CoreV1().Services(names.namespace).Get(ctx, names.service, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		if _, err := p.client.CoreV1().Services(names.namespace).Create(ctx, desired(""), metav1.CreateOptions{}); err == nil {
			return nil
		} else if !apierrors.IsAlreadyExists(err) {
			return err
		}
		// Lost a create race: re-read and fall through to the ownership check.
		if existing, err = p.client.CoreV1().Services(names.namespace).Get(ctx, names.service, metav1.GetOptions{}); err != nil {
			return err
		}
	}
	if err := verifyOwnership(existing, labels); err != nil {
		return err
	}
	updated := existing.DeepCopy()
	updated.Spec = desired(existing.Spec.ClusterIP).Spec
	_, err = p.client.CoreV1().Services(names.namespace).Update(ctx, updated, metav1.UpdateOptions{})
	return err
}

// desiredDeployment builds the full single-replica stack for running-directed
// actions; restartMarker (when non-empty) rolls the pod template.
func (p *Provisioner) desiredDeployment(cmd *platformv1.WorkerDatabaseCommand, names stackNames, labels map[string]string, spec engineSpec, replicas int32, restartMarker string) *appsv1.Deployment {
	container := corev1.Container{
		Name:         "db",
		Image:        spec.image + ":" + cmd.Version,
		Command:      engineCommand(cmd),
		Ports:        []corev1.ContainerPort{{Name: "tcp", ContainerPort: spec.port, Protocol: corev1.ProtocolTCP}},
		Env:          engineEnv(cmd),
		VolumeMounts: []corev1.VolumeMount{{Name: dataVolumeName, MountPath: spec.mountPath}},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:        corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: readinessCommand(cmd, spec)}},
			InitialDelaySeconds: initialDelayProbe,
			PeriodSeconds:       periodProbeSeconds,
			FailureThreshold:    failureThreshold,
		},
		Resources: corev1.ResourceRequirements{
			Requests: resourcesFor(cmd),
			Limits:   resourcesFor(cmd),
		},
	}
	template := corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{container},
			Volumes: []corev1.Volume{{
				Name:         dataVolumeName,
				VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: names.dataVolume}},
			}},
		},
	}
	if restartMarker != "" {
		if template.Annotations == nil {
			template.Annotations = map[string]string{}
		}
		template.Annotations[LabelRestartedAt] = restartMarker
	}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: names.workload, Namespace: names.namespace, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			// Recreate is mandatory for single-replica stateful workloads on a
			// ReadWriteOnce volume: the old pod must release the volume first.
			Replicas: ptr(replicas),
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: template,
		},
	}
}

// resourcesFor builds equal requests/limits (Guaranteed QoS) from the
// command sizing so the database gets its reserved share on 2C4G nodes.
func resourcesFor(cmd *platformv1.WorkerDatabaseCommand) corev1.ResourceList {
	return corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse(strconv.FormatInt(int64(cmd.CpuMillis), 10) + "m"),
		corev1.ResourceMemory: resource.MustParse(strconv.FormatInt(int64(cmd.MemoryMib), 10) + "Mi"),
	}
}

// engineCommand overrides the image entrypoint for Redis so append-only
// persistence and password auth are baked into the pod spec. Postgres and
// MySQL keep the official entrypoints.
func engineCommand(cmd *platformv1.WorkerDatabaseCommand) []string {
	if cmd.Engine == "REDIS" {
		return []string{"redis-server", "--appendonly", "yes", "--requirepass", "$(REDIS_PASSWORD)"}
	}
	return nil
}

// engineEnv builds the engine-specific environment from the auth Secret;
// passwords are referenced, never inlined into the pod spec.
func engineEnv(cmd *platformv1.WorkerDatabaseCommand) []corev1.EnvVar {
	secretRef := func(key string) *corev1.EnvVarSource {
		return &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: "db-" + cmd.Name + "-auth"},
			Key:                  key,
		}}
	}
	switch cmd.Engine {
	case "POSTGRES":
		return []corev1.EnvVar{
			{Name: "POSTGRES_USER", ValueFrom: secretRef(secretUsernameKey)},
			{Name: "POSTGRES_PASSWORD", ValueFrom: secretRef(secretPasswordKey)},
			{Name: "POSTGRES_DB", ValueFrom: secretRef(secretDatabaseKey)},
			// A pgdata subdirectory keeps the mount root clean for initdb.
			{Name: "PGDATA", Value: "/var/lib/postgresql/data/pgdata"},
		}
	case "REDIS":
		return []corev1.EnvVar{
			{Name: "REDIS_PASSWORD", ValueFrom: secretRef(secretPasswordKey)},
		}
	case "MYSQL":
		return []corev1.EnvVar{
			{Name: "MYSQL_ROOT_PASSWORD", ValueFrom: secretRef(secretPasswordKey)},
			{Name: "MYSQL_USER", ValueFrom: secretRef(secretUsernameKey)},
			{Name: "MYSQL_PASSWORD", ValueFrom: secretRef(secretPasswordKey)},
			{Name: "MYSQL_DATABASE", ValueFrom: secretRef(secretDatabaseKey)},
		}
	}
	return nil
}

// readinessCommand builds the engine readiness probe. Redis needs a shell for
// env expansion (exec probes are not shell-interpolated).
func readinessCommand(cmd *platformv1.WorkerDatabaseCommand, spec engineSpec) []string {
	switch cmd.Engine {
	case "POSTGRES":
		return []string{"pg_isready", "-U", cmd.Username, "-d", cmd.DatabaseName}
	case "REDIS":
		return []string{"sh", "-c", `redis-cli -a "$REDIS_PASSWORD" ping`}
	case "MYSQL":
		return []string{"mysqladmin", "ping", "-h", "127.0.0.1"}
	}
	return []string{"/bin/true"}
}

// applyStack converges Secret + PVC + Service + Deployment and reports
// readiness. It handles APPLY / START / RESTART; RESTART rolls the pod
// template with the restart marker (falling back to the generation so a
// marker-less restart still takes effect exactly once).
func (p *Provisioner) applyStack(ctx context.Context, cmd *platformv1.WorkerDatabaseCommand, names stackNames, labels map[string]string, spec engineSpec) (*platformv1.WorkerDatabaseObservation, error) {
	if err := p.ensureNamespace(ctx, names.namespace, cmd.WorkspaceId); err != nil {
		return nil, err
	}
	if err := p.upsertSecret(ctx, cmd, names, labels); err != nil {
		return nil, err
	}
	if err := p.upsertPersistentVolumeClaim(ctx, cmd, names, labels); err != nil {
		return nil, err
	}
	if err := p.upsertService(ctx, cmd, names, labels, spec.port); err != nil {
		return nil, err
	}
	restartMarker := ""
	if cmd.Action == ActionRestart {
		restartMarker = cmd.RestartMarker
		if restartMarker == "" {
			restartMarker = "g" + strconv.FormatInt(cmd.Generation, 10)
		}
	}
	desired := p.desiredDeployment(cmd, names, labels, spec, 1, restartMarker)
	existing, err := p.client.AppsV1().Deployments(names.namespace).Get(ctx, names.workload, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = p.client.AppsV1().Deployments(names.namespace).Create(ctx, desired, metav1.CreateOptions{})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else {
		if err := verifyOwnership(existing, labels); err != nil {
			return nil, err
		}
		updated := existing.DeepCopy()
		updated.Spec = desired.Spec
		if _, err := p.client.AppsV1().Deployments(names.namespace).Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
			return nil, err
		}
	}
	current, err := p.client.AppsV1().Deployments(names.namespace).Get(ctx, names.workload, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	state := "PROVISIONING"
	if current.Status.ReadyReplicas >= 1 {
		state = "RUNNING"
	}
	return observation(cmd, names, spec, state), nil
}

// stopStack scales the Deployment to zero and preserves the PVC, Secret and
// Service. A missing Deployment means there is nothing to stop.
func (p *Provisioner) stopStack(ctx context.Context, cmd *platformv1.WorkerDatabaseCommand, names stackNames, labels map[string]string, spec engineSpec) (*platformv1.WorkerDatabaseObservation, error) {
	existing, err := p.client.AppsV1().Deployments(names.namespace).Get(ctx, names.workload, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return observation(cmd, names, spec, "STOPPED"), nil
	}
	if err != nil {
		return nil, err
	}
	if err := verifyOwnership(existing, labels); err != nil {
		return nil, err
	}
	updated := existing.DeepCopy()
	updated.Spec.Replicas = ptr(int32(0))
	if _, err := p.client.AppsV1().Deployments(names.namespace).Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return nil, err
	}
	return observation(cmd, names, spec, "STOPPED"), nil
}

// deleteOwnedIfPresent fetches one object, verifies ownership and deletes
// it; a missing object is skipped so deletion stays idempotent. The error
// must be checked before the returned object: typed clients (and the fake
// clientset) return a non-nil empty default object alongside NotFound.
func deleteOwnedIfPresent[T metav1.Object](ctx context.Context, get func(context.Context, string, metav1.GetOptions) (T, error), del func(context.Context, string, metav1.DeleteOptions) error, namespace, name string, labels map[string]string) error {
	existing, err := get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if err := verifyOwnership(existing, labels); err != nil {
		return err
	}
	if err := del(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// deleteStack removes Deployment, Service and Secret (each ownership
// verified before deletion), and the data PVC only when delete_volume is
// set. Missing objects are skipped so deletion is idempotent. The namespace
// itself is never removed.
func (p *Provisioner) deleteStack(ctx context.Context, cmd *platformv1.WorkerDatabaseCommand, names stackNames, labels map[string]string) (*platformv1.WorkerDatabaseObservation, error) {
	// Deployment first so no new pod can mount the volume while the stack is
	// being torn down.
	if err := deleteOwnedIfPresent(ctx,
		p.client.AppsV1().Deployments(names.namespace).Get,
		p.client.AppsV1().Deployments(names.namespace).Delete,
		names.namespace, names.workload, labels); err != nil {
		return nil, err
	}
	if err := deleteOwnedIfPresent(ctx,
		p.client.CoreV1().Services(names.namespace).Get,
		p.client.CoreV1().Services(names.namespace).Delete,
		names.namespace, names.service, labels); err != nil {
		return nil, err
	}
	if err := deleteOwnedIfPresent(ctx,
		p.client.CoreV1().Secrets(names.namespace).Get,
		p.client.CoreV1().Secrets(names.namespace).Delete,
		names.namespace, names.authSecret, labels); err != nil {
		return nil, err
	}
	if cmd.DeleteVolume {
		if err := deleteOwnedIfPresent(ctx,
			p.client.CoreV1().PersistentVolumeClaims(names.namespace).Get,
			p.client.CoreV1().PersistentVolumeClaims(names.namespace).Delete,
			names.namespace, names.dataVolume, labels); err != nil {
			return nil, err
		}
	}
	return &platformv1.WorkerDatabaseObservation{
		WorkspaceId:        cmd.WorkspaceId,
		DatabaseId:         cmd.DatabaseId,
		Generation:         cmd.Generation,
		Deleted:            true,
		CollectedUnixMilli: time.Now().UnixMilli(),
	}, nil
}
