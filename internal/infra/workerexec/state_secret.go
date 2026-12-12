package workerexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

// ParseStateSecretRef 解析 "<namespace>/<name>" 格式的 Kubernetes Secret 引用。
func ParseStateSecretRef(ref string) (namespace, name string, err error) {
	parts := strings.Split(strings.TrimSpace(ref), "/")
	if len(parts) != 2 || len(validation.IsDNS1123Label(parts[0])) != 0 || len(validation.IsDNS1123Subdomain(parts[1])) != 0 {
		return "", "", errors.New("workerexec: --state-secret 必须为 <namespace>/<name> 格式的合法 Kubernetes Secret 名称")
	}
	return parts[0], parts[1], nil
}

// RestoreStateFromSecret 从 Kubernetes Secret 恢复 worker mTLS 证书与身份文件到本地状态目录，
// 使容器化 yumme-worker 无需任何 PVC 即可在重启或跨节点漂移后保持身份连续性。
// Secret 不存在时返回 (false, nil)，交由上层走一次性注册码首次登记。
func RestoreStateFromSecret(ctx context.Context, client kubernetes.Interface, namespace, name, stateDir string) (bool, error) {
	if client == nil || stateDir == "" {
		return false, errors.New("workerexec: 恢复状态 Secret 需要有效的 kube client 与 state-dir")
	}
	secret, err := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("workerexec: 读取状态 Secret %s/%s 失败: %w", namespace, name, err)
	}
	required := []string{StateKeyFile, StateCertFile, StateCAFile, StateIdentityFile}
	for _, key := range required {
		if len(secret.Data[key]) == 0 {
			return false, fmt.Errorf("workerexec: 状态 Secret %s/%s 缺少必需键 %s", namespace, name, key)
		}
	}
	if err := prepareStateDirectory(stateDir); err != nil {
		return false, err
	}
	for _, key := range required {
		if err := replaceStateFile(stateDir, key, secret.Data[key]); err != nil {
			return false, err
		}
	}
	// 恢复后立刻按与磁盘一致的严格规则核验私钥、证书、CA 与身份文件。
	if _, _, _, _, err := LoadNodeState(stateDir); err != nil {
		return false, fmt.Errorf("workerexec: 从状态 Secret %s/%s 恢复的身份材料无效: %w", namespace, name, err)
	}
	return true, nil
}

// SyncStateToSecret 将本地状态目录中已核验的 worker 证书与身份原子同步回 Kubernetes Secret，
// 供首次自动登记与 7 天轮换窗换证后持久保存。
func SyncStateToSecret(ctx context.Context, client kubernetes.Interface, namespace, name, stateDir string) error {
	if client == nil || stateDir == "" {
		return errors.New("workerexec: 同步状态 Secret 需要有效的 kube client 与 state-dir")
	}
	keyPEM, certPEM, caPEM, state, err := LoadNodeState(stateDir)
	if err != nil {
		return err
	}
	identityJSON, err := json.Marshal(state)
	if err != nil {
		return err
	}
	data := map[string][]byte{
		StateKeyFile:      keyPEM,
		StateCertFile:     certPEM,
		StateCAFile:       caPEM,
		StateIdentityFile: identityJSON,
	}
	api := client.CoreV1().Secrets(namespace)
	existing, err := api.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = api.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
				Labels:    map[string]string{"yumme.dev/managed-by": "worker"},
			},
			Type: corev1.SecretTypeOpaque,
			Data: data,
		}, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("workerexec: 创建状态 Secret %s/%s 失败: %w", namespace, name, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("workerexec: 查询状态 Secret %s/%s 失败: %w", namespace, name, err)
	}
	updated := existing.DeepCopy()
	if updated.Labels == nil {
		updated.Labels = map[string]string{}
	}
	updated.Labels["yumme.dev/managed-by"] = "worker"
	updated.Data = data
	if _, err := api.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("workerexec: 更新状态 Secret %s/%s 失败: %w", namespace, name, err)
	}
	return nil
}
