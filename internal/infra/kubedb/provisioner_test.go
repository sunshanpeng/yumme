package kubedb

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	platformv1 "github.com/sunshanpeng/yumme/gen/go/platform/v1"
)

// command builds a fully populated APPLY command for a Postgres database in
// workspace 1001 / space demo; tests tweak fields from this baseline.
func command(action string) *platformv1.WorkerDatabaseCommand {
	return &platformv1.WorkerDatabaseCommand{
		WorkspaceId: "1001", DatabaseId: "2002", SpaceSlug: "demo", Name: "main",
		Engine: "POSTGRES", Version: "18-alpine", Action: action, Generation: 3,
		StorageSizeGib: 2, CpuMillis: 250, MemoryMib: 256,
		Username: "yumme", DatabaseName: "app", Password: []byte("s3cret-password-24ch"),
		RestartMarker: "g3",
	}
}

func newProvisioner(t *testing.T) (*Provisioner, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset()
	provisioner, err := NewProvisioner(client, Config{})
	if err != nil {
		t.Fatal(err)
	}
	return provisioner, client
}

func mustApply(t *testing.T, p *Provisioner, cmd *platformv1.WorkerDatabaseCommand) *platformv1.WorkerDatabaseObservation {
	t.Helper()
	observation, err := p.Apply(context.Background(), cmd)
	if err != nil {
		t.Fatalf("Apply(%s) = %v", cmd.Action, err)
	}
	return observation
}

func getDeployment(t *testing.T, client *fake.Clientset, name string) *appsv1.Deployment {
	t.Helper()
	deployment, err := client.AppsV1().Deployments("prod-demo").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment %s: %v", name, err)
	}
	return deployment
}

func getSecret(t *testing.T, client *fake.Clientset, name string) *corev1.Secret {
	t.Helper()
	secret, err := client.CoreV1().Secrets("prod-demo").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get secret %s: %v", name, err)
	}
	return secret
}

func getPVC(t *testing.T, client *fake.Clientset, name string) *corev1.PersistentVolumeClaim {
	t.Helper()
	claim, err := client.CoreV1().PersistentVolumeClaims("prod-demo").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pvc %s: %v", name, err)
	}
	return claim
}

func envOf(container corev1.Container) map[string]corev1.EnvVar {
	result := map[string]corev1.EnvVar{}
	for _, env := range container.Env {
		result[env.Name] = env
	}
	return result
}

func secretRef(env corev1.EnvVar, secret, key string) bool {
	return env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil &&
		env.ValueFrom.SecretKeyRef.LocalObjectReference.Name == secret && env.ValueFrom.SecretKeyRef.Key == key
}

// ownershipLabelsEverywhere asserts the strict identity labels exist on every
// stack object so foreign objects can never be mutated or deleted.
func ownershipLabelsEverywhere(t *testing.T, client *fake.Clientset) {
	t.Helper()
	ctx := context.Background()
	labels := map[string]string{
		LabelManaged:      managedByValue,
		LabelResourceKind: resourceKindValue,
		LabelWorkspace:    "1001",
		LabelDatabase:     "2002",
	}
	check := func(actual map[string]string) {
		for key, value := range labels {
			if actual[key] != value {
				t.Fatalf("ownership labels = %v, want key %s=%s", actual, key, value)
			}
		}
	}
	namespace, err := client.CoreV1().Namespaces().Get(ctx, "prod-demo", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get namespace: %v", err)
	}
	if namespace.Labels[LabelManaged] != "worker" || namespace.Labels[LabelWorkspace] != "1001" || namespace.Labels["yumme.dev/env"] != envProd || namespace.Labels["yumme.dev/role"] != "runtime" {
		t.Fatalf("namespace labels = %v", namespace.Labels)
	}
	check(getSecret(t, client, "db-main-auth").Labels)
	check(getPVC(t, client, "db-main-data").Labels)
	service, err := client.CoreV1().Services("prod-demo").Get(ctx, "db-main", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get service: %v", err)
	}
	check(service.Labels)
	check(getDeployment(t, client, "db-main").Labels)
	check(getDeployment(t, client, "db-main").Spec.Template.Labels)
}

func TestApplyPostgresStack(t *testing.T) {
	p, client := newProvisioner(t)
	ctx := context.Background()
	observation := mustApply(t, p, command(ActionApply))
	if observation.State != "PROVISIONING" || observation.Deleted {
		t.Fatalf("fresh observation = %+v", observation)
	}
	if observation.ServiceHost != "db-main.prod-demo.svc.cluster.local" || observation.ServicePort != 5432 {
		t.Fatalf("service endpoint = %s:%d", observation.ServiceHost, observation.ServicePort)
	}
	if observation.WorkspaceId != "1001" || observation.DatabaseId != "2002" || observation.Generation != 3 {
		t.Fatalf("identity echo = %+v", observation)
	}
	ownershipLabelsEverywhere(t, client)

	// Auth Secret carries username/password/database keys.
	secret := getSecret(t, client, "db-main-auth")
	if string(secret.Data[secretUsernameKey]) != "yumme" || string(secret.Data[secretPasswordKey]) != "s3cret-password-24ch" || string(secret.Data[secretDatabaseKey]) != "app" {
		t.Fatalf("secret data = %v", secret.Data)
	}

	// PVC is ReadWriteOnce with the requested size.
	claim := getPVC(t, client, "db-main-data")
	if len(claim.Spec.AccessModes) != 1 || claim.Spec.AccessModes[0] != corev1.ReadWriteOnce {
		t.Fatalf("access modes = %v", claim.Spec.AccessModes)
	}
	storage := claim.Spec.Resources.Requests[corev1.ResourceStorage]
	if storage.String() != "2Gi" {
		t.Fatalf("storage request = %v", claim.Spec.Resources.Requests)
	}
	if claim.Spec.StorageClassName != nil {
		t.Fatalf("storage class should be unset, got %s", *claim.Spec.StorageClassName)
	}

	// Service is ClusterIP on the engine port.
	service, err := client.CoreV1().Services("prod-demo").Get(ctx, "db-main", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if service.Spec.Type != corev1.ServiceTypeClusterIP || len(service.Spec.Ports) != 1 || service.Spec.Ports[0].Port != 5432 {
		t.Fatalf("service = %+v", service.Spec)
	}

	// Deployment converges to one replica with Recreate strategy and engine env.
	deployment := getDeployment(t, client, "db-main")
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
		t.Fatalf("replicas = %v", deployment.Spec.Replicas)
	}
	if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Fatalf("strategy = %s", deployment.Spec.Strategy.Type)
	}
	container := deployment.Spec.Template.Spec.Containers[0]
	if container.Image != "docker.io/library/postgres:18-alpine" {
		t.Fatalf("image = %s", container.Image)
	}
	if container.Name != "db" || container.Ports[0].ContainerPort != 5432 {
		t.Fatalf("container = %+v", container)
	}
	env := envOf(container)
	if !secretRef(env["POSTGRES_PASSWORD"], "db-main-auth", secretPasswordKey) ||
		!secretRef(env["POSTGRES_USER"], "db-main-auth", secretUsernameKey) ||
		!secretRef(env["POSTGRES_DB"], "db-main-auth", secretDatabaseKey) {
		t.Fatalf("postgres env = %+v", container.Env)
	}
	if env["PGDATA"].Value != "/var/lib/postgresql/data/pgdata" {
		t.Fatalf("PGDATA = %+v", env["PGDATA"])
	}
	if len(container.VolumeMounts) != 1 || container.VolumeMounts[0].MountPath != "/var/lib/postgresql/data" {
		t.Fatalf("mounts = %+v", container.VolumeMounts)
	}
	if container.ReadinessProbe == nil || container.ReadinessProbe.Exec == nil {
		t.Fatalf("readiness probe missing")
	}
	if probe := container.ReadinessProbe.Exec.Command; len(probe) != 5 || probe[0] != "pg_isready" || probe[1] != "-U" || probe[2] != "yumme" || probe[3] != "-d" || probe[4] != "app" {
		t.Fatalf("probe = %v", probe)
	}
	requests := container.Resources.Requests
	limits := container.Resources.Limits
	requestCPU := requests.Cpu()
	requestMemory := requests.Memory()
	limitCPU := limits.Cpu()
	limitMemory := limits.Memory()
	if requestCPU.String() != "250m" || requestMemory.String() != "256Mi" || limitCPU.String() != "250m" || limitMemory.String() != "256Mi" {
		t.Fatalf("resources requests=%v limits=%v", requests, limits)
	}
	volumes := deployment.Spec.Template.Spec.Volumes
	if len(volumes) != 1 || volumes[0].PersistentVolumeClaim == nil || volumes[0].PersistentVolumeClaim.ClaimName != "db-main-data" {
		t.Fatalf("volumes = %+v", volumes)
	}

	// Re-apply converges idempotently against owned objects (no ownership error).
	if _, err := p.Apply(ctx, command(ActionApply)); err != nil {
		t.Fatalf("re-apply = %v", err)
	}

	// Once the deployment reports a ready replica the observation flips to RUNNING.
	deployment.Status.ReadyReplicas = 1
	if _, err := client.AppsV1().Deployments("prod-demo").UpdateStatus(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	observation = mustApply(t, p, command(ActionApply))
	if observation.State != "RUNNING" {
		t.Fatalf("ready observation = %+v", observation)
	}
}

func TestApplyRedisAndMySQLStacks(t *testing.T) {
	p, client := newProvisioner(t)

	redis := command(ActionApply)
	redis.Name, redis.Engine, redis.Version, redis.DatabaseName, redis.Username = "cache", "REDIS", "8-alpine", "", ""
	observation := mustApply(t, p, redis)
	if observation.ServicePort != 6379 || observation.ServiceHost != "db-cache.prod-demo.svc.cluster.local" {
		t.Fatalf("redis observation = %+v", observation)
	}
	redisContainer := getDeployment(t, client, "db-cache").Spec.Template.Spec.Containers[0]
	if redisContainer.Image != "docker.io/library/redis:8-alpine" {
		t.Fatalf("redis image = %s", redisContainer.Image)
	}
	wantCommand := []string{"redis-server", "--appendonly", "yes", "--requirepass", "$(REDIS_PASSWORD)"}
	for i, arg := range wantCommand {
		if redisContainer.Command[i] != arg {
			t.Fatalf("redis command = %v", redisContainer.Command)
		}
	}
	redisEnv := envOf(redisContainer)
	if !secretRef(redisEnv["REDIS_PASSWORD"], "db-cache-auth", secretPasswordKey) {
		t.Fatalf("redis env = %+v", redisContainer.Env)
	}
	probe := redisContainer.ReadinessProbe.Exec.Command
	if len(probe) != 3 || probe[0] != "sh" || probe[1] != "-c" || probe[2] != `redis-cli -a "$REDIS_PASSWORD" ping` {
		t.Fatalf("redis probe = %v", probe)
	}
	if len(redisContainer.VolumeMounts) != 1 || redisContainer.VolumeMounts[0].MountPath != "/data" {
		t.Fatalf("redis mounts = %+v", redisContainer.VolumeMounts)
	}
	redisSecret := getSecret(t, client, "db-cache-auth")
	if len(redisSecret.Data[secretUsernameKey]) != 0 || len(redisSecret.Data[secretDatabaseKey]) != 0 {
		t.Fatalf("redis secret should keep empty username/database: %v", redisSecret.Data)
	}

	mysql := command(ActionApply)
	mysql.Name, mysql.Engine, mysql.Version = "billing", "MYSQL", "8.4"
	observation = mustApply(t, p, mysql)
	if observation.ServicePort != 3306 {
		t.Fatalf("mysql observation = %+v", observation)
	}
	mysqlContainer := getDeployment(t, client, "db-billing").Spec.Template.Spec.Containers[0]
	if mysqlContainer.Image != "docker.io/library/mysql:8.4" {
		t.Fatalf("mysql image = %s", mysqlContainer.Image)
	}
	mysqlEnv := envOf(mysqlContainer)
	if !secretRef(mysqlEnv["MYSQL_ROOT_PASSWORD"], "db-billing-auth", secretPasswordKey) ||
		!secretRef(mysqlEnv["MYSQL_USER"], "db-billing-auth", secretUsernameKey) ||
		!secretRef(mysqlEnv["MYSQL_PASSWORD"], "db-billing-auth", secretPasswordKey) ||
		!secretRef(mysqlEnv["MYSQL_DATABASE"], "db-billing-auth", secretDatabaseKey) {
		t.Fatalf("mysql env = %+v", mysqlContainer.Env)
	}
	probe = mysqlContainer.ReadinessProbe.Exec.Command
	if len(probe) != 4 || probe[0] != "mysqladmin" || probe[1] != "ping" || probe[2] != "-h" || probe[3] != "127.0.0.1" {
		t.Fatalf("mysql probe = %v", probe)
	}
	if len(mysqlContainer.VolumeMounts) != 1 || mysqlContainer.VolumeMounts[0].MountPath != "/var/lib/mysql" {
		t.Fatalf("mysql mounts = %+v", mysqlContainer.VolumeMounts)
	}
}

func TestRestartAnnotatesPodTemplate(t *testing.T) {
	p, client := newProvisioner(t)
	mustApply(t, p, command(ActionApply))
	restart := command(ActionRestart)
	restart.Generation, restart.RestartMarker = 4, "g4"
	mustApply(t, p, restart)
	deployment := getDeployment(t, client, "db-main")
	if deployment.Spec.Template.Annotations[LabelRestartedAt] != "g4" {
		t.Fatalf("restart annotation = %v", deployment.Spec.Template.Annotations)
	}

	// A marker-less restart falls back to the generation so it still rolls once.
	fallback := command(ActionRestart)
	fallback.Generation, fallback.RestartMarker = 5, ""
	mustApply(t, p, fallback)
	deployment = getDeployment(t, client, "db-main")
	if deployment.Spec.Template.Annotations[LabelRestartedAt] != "g5" {
		t.Fatalf("fallback annotation = %v", deployment.Spec.Template.Annotations)
	}
}

func TestStopScalesToZeroAndPreservesVolume(t *testing.T) {
	p, client := newProvisioner(t)
	mustApply(t, p, command(ActionApply))
	observation := mustApply(t, p, command(ActionStop))
	if observation.State != "STOPPED" || observation.Deleted {
		t.Fatalf("stop observation = %+v", observation)
	}
	deployment := getDeployment(t, client, "db-main")
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 0 {
		t.Fatalf("stopped replicas = %v", deployment.Spec.Replicas)
	}
	// PVC and Secret survive the stop.
	getPVC(t, client, "db-main-data")
	getSecret(t, client, "db-main-auth")

	// Start converges back to one replica.
	observation = mustApply(t, p, command(ActionStart))
	deployment = getDeployment(t, client, "db-main")
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 {
		t.Fatalf("started replicas = %v", deployment.Spec.Replicas)
	}
	if observation.State == "" {
		t.Fatalf("start observation = %+v", observation)
	}

	// Stopping a database that was never applied is a converged no-op.
	empty, emptyClient := newProvisioner(t)
	observation = mustApply(t, empty, command(ActionStop))
	if observation.State != "STOPPED" || observation.Deleted {
		t.Fatalf("no-op stop observation = %+v", observation)
	}
	if _, err := emptyClient.AppsV1().Deployments("prod-demo").Get(context.Background(), "db-main", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("stop should not create a deployment: %v", err)
	}
}

func TestDeleteStackAndOptionalVolume(t *testing.T) {
	p, client := newProvisioner(t)
	mustApply(t, p, command(ActionApply))

	// Delete without volume: stack is removed, data volume survives.
	observation := mustApply(t, p, command(ActionDelete))
	if !observation.Deleted || observation.State != "" {
		t.Fatalf("delete observation = %+v", observation)
	}
	ctx := context.Background()
	if _, err := client.AppsV1().Deployments("prod-demo").Get(ctx, "db-main", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("deployment should be gone: %v", err)
	}
	if _, err := client.CoreV1().Services("prod-demo").Get(ctx, "db-main", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("service should be gone: %v", err)
	}
	if _, err := client.CoreV1().Secrets("prod-demo").Get(ctx, "db-main-auth", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("secret should be gone: %v", err)
	}
	getPVC(t, client, "db-main-data")

	// Delete with volume removes the data volume too.
	withVolume := command(ActionDelete)
	withVolume.DeleteVolume = true
	observation = mustApply(t, p, withVolume)
	if !observation.Deleted {
		t.Fatalf("delete observation = %+v", observation)
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("prod-demo").Get(ctx, "db-main-data", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pvc should be gone: %v", err)
	}

	// Deleting an already-deleted stack stays idempotent.
	observation = mustApply(t, p, withVolume)
	if !observation.Deleted {
		t.Fatalf("idempotent delete observation = %+v", observation)
	}
}

func TestRefusesForeignObjects(t *testing.T) {
	ctx := context.Background()

	// A foreign Secret (platform label mismatch) must never be mutated.
	p, client := newProvisioner(t)
	foreign := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "db-main-auth", Namespace: "prod-demo", Labels: map[string]string{LabelManaged: "worker"}},
		Data:       map[string][]byte{secretPasswordKey: []byte("attacker")},
	}
	if _, err := client.CoreV1().Secrets("prod-demo").Create(ctx, foreign, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	_, err := p.Apply(ctx, command(ActionApply))
	if !errors.Is(err, ErrOwnership) {
		t.Fatalf("foreign secret apply = %v", err)
	}
	still, err := client.CoreV1().Secrets("prod-demo").Get(ctx, "db-main-auth", metav1.GetOptions{})
	if err != nil || string(still.Data[secretPasswordKey]) != "attacker" {
		t.Fatalf("foreign secret must stay untouched: %v %v", still, err)
	}

	// A foreign Deployment blocks apply and delete.
	p, client = newProvisioner(t)
	foreignDeployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "db-main", Namespace: "prod-demo", Labels: map[string]string{LabelWorkspace: "9999"}}}
	if _, err := client.AppsV1().Deployments("prod-demo").Create(ctx, foreignDeployment, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Apply(ctx, command(ActionApply)); !errors.Is(err, ErrOwnership) {
		t.Fatalf("foreign deployment apply = %v", err)
	}
	if _, err := p.Apply(ctx, command(ActionDelete)); !errors.Is(err, ErrOwnership) {
		t.Fatalf("foreign deployment delete = %v", err)
	}
	if _, err := client.AppsV1().Deployments("prod-demo").Get(ctx, "db-main", metav1.GetOptions{}); err != nil {
		t.Fatalf("foreign deployment must stay: %v", err)
	}

	// A foreign PVC blocks volume deletion and survives the attempt.
	p, client = newProvisioner(t)
	// Build a partially foreign stack: deployment owned, PVC relabeled.
	mustApply(t, p, command(ActionApply))
	claim := getPVC(t, client, "db-main-data")
	claim.Labels[LabelDatabase] = "other"
	if _, err := client.CoreV1().PersistentVolumeClaims("prod-demo").Update(ctx, claim, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	withVolume := command(ActionDelete)
	withVolume.DeleteVolume = true
	if _, err := p.Apply(ctx, withVolume); !errors.Is(err, ErrOwnership) {
		t.Fatalf("foreign pvc delete = %v", err)
	}
	getPVC(t, client, "db-main-data")

	// A foreign Secret blocks credential deletion too.
	p, client = newProvisioner(t)
	mustApply(t, p, command(ActionApply))
	secret := getSecret(t, client, "db-main-auth")
	secret.Labels[LabelManaged] = "attacker"
	if _, err := client.CoreV1().Secrets("prod-demo").Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Apply(ctx, command(ActionDelete)); !errors.Is(err, ErrOwnership) {
		t.Fatalf("foreign secret delete = %v", err)
	}
	if _, err := client.CoreV1().Secrets("prod-demo").Get(ctx, "db-main-auth", metav1.GetOptions{}); err != nil {
		t.Fatalf("foreign secret must stay: %v", err)
	}
}

func TestRejectsInvalidCommands(t *testing.T) {
	p, client := newProvisioner(t)
	cases := map[string]func(*platformv1.WorkerDatabaseCommand){
		"bad engine":      func(c *platformv1.WorkerDatabaseCommand) { c.Engine = "ORACLE" },
		"bad name":        func(c *platformv1.WorkerDatabaseCommand) { c.Name = "Main_1" },
		"bad slug":        func(c *platformv1.WorkerDatabaseCommand) { c.SpaceSlug = "Demo Space" },
		"no workspace":    func(c *platformv1.WorkerDatabaseCommand) { c.WorkspaceId = "" },
		"no database id":  func(c *platformv1.WorkerDatabaseCommand) { c.DatabaseId = "" },
		"zero generation": func(c *platformv1.WorkerDatabaseCommand) { c.Generation = 0 },
		"bad version":     func(c *platformv1.WorkerDatabaseCommand) { c.Version = "18 alpine" },
		"bad storage":     func(c *platformv1.WorkerDatabaseCommand) { c.StorageSizeGib = 0 },
		"bad cpu":         func(c *platformv1.WorkerDatabaseCommand) { c.CpuMillis = 50 },
		"bad memory":      func(c *platformv1.WorkerDatabaseCommand) { c.MemoryMib = 100 },
		"bad action":      func(c *platformv1.WorkerDatabaseCommand) { c.Action = "DESTROY" },
	}
	for name, mutate := range cases {
		cmd := command(ActionApply)
		mutate(cmd)
		if _, err := p.Apply(context.Background(), cmd); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	if _, err := p.Apply(context.Background(), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil command: %v", err)
	}
	if _, err := NewProvisioner(nil, Config{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil client: %v", err)
	}
	// System namespaces are refused unconditionally.
	if err := p.ensureNamespace(context.Background(), systemNamespace, "1001"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("kube-system: %v", err)
	}
	if err := p.ensureNamespace(context.Background(), platformNamespace, "1001"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("yumme-system: %v", err)
	}
	// Nothing was created by the rejected commands.
	list, err := client.AppsV1().Deployments("prod-demo").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("rejected commands must not create objects: %v", list.Items)
	}
}

func TestStorageClassAndCustomConfig(t *testing.T) {
	client := fake.NewSimpleClientset()
	p, err := NewProvisioner(client, Config{StorageClass: "local-path", ClusterMode: true})
	if err != nil {
		t.Fatal(err)
	}
	mustApply(t, p, command(ActionApply))
	claim := getPVC(t, client, "db-main-data")
	if claim.Spec.StorageClassName == nil || *claim.Spec.StorageClassName != "local-path" {
		t.Fatalf("storage class = %v", claim.Spec.StorageClassName)
	}
}
