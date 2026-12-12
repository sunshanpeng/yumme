package workerexec

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"

	"k8s.io/client-go/kubernetes/fake"
)

func TestParseStateSecretRef(t *testing.T) {
	ns, name, err := ParseStateSecretRef("yumme-system/yumme-worker-identity")
	if err != nil || ns != "yumme-system" || name != "yumme-worker-identity" {
		t.Fatalf("合法 Secret 引用解析失败: %q %q %v", ns, name, err)
	}
	for _, bad := range []string{"", "only-name", "a/b/c", "BadNS/name", "ns/Bad_Name"} {
		if _, _, err := ParseStateSecretRef(bad); err == nil {
			t.Fatalf("非法 Secret 引用 %q 必须被拒绝", bad)
		}
	}
}

func TestSyncAndRestoreStateSecretRoundTrip(t *testing.T) {
	caKey, caCert, caPEM := testCA(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Token string `json:"token"`
			CSR   string `json:"csr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		block, _ := pem.Decode([]byte(body.CSR))
		req, err := x509.ParseCertificateRequest(block.Bytes)
		if err != nil {
			http.Error(w, "bad csr", http.StatusBadRequest)
			return
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(11),
			Subject:      pkix.Name{CommonName: "worker-1"},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, req.PublicKey, caKey)
		if err != nil {
			http.Error(w, "sign", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"nodeId":      "node-1",
			"workerId":    "worker-1",
			"serial":      "11",
			"certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
			"ca":          string(caPEM),
			"notAfter":    "2030-01-01T00:00:00Z",
			"rotateAfter": "2029-12-01T00:00:00Z",
		})
	}))
	defer server.Close()

	client := fake.NewClientset()
	ctx := context.Background()

	// 初始 Secret 不存在时返回 (false, nil)。
	firstDir := filepath.Join(t.TempDir(), "state-1")
	restored, err := RestoreStateFromSecret(ctx, client, "yumme-system", "yumme-worker-identity", firstDir)
	if err != nil || restored {
		t.Fatalf("不存在的 Secret 应返回 (false, nil)，实际: %v %v", restored, err)
	}

	// 首次注册并同步到 K8s Secret。
	serverCAPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if _, err := Register(ctx, RegisterOptions{Server: server.URL, Token: "once-token", StateDir: firstDir, ServerCA: serverCAPEM}); err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if err := SyncStateToSecret(ctx, client, "yumme-system", "yumme-worker-identity", firstDir); err != nil {
		t.Fatalf("同步到 Secret 失败: %v", err)
	}

	// 模拟 Pod 重建（全新的空 emptyDir 目录）：仅靠 Secret 即可完整恢复身份材料。
	rebornDir := filepath.Join(t.TempDir(), "state-reborn")
	restored, err = RestoreStateFromSecret(ctx, client, "yumme-system", "yumme-worker-identity", rebornDir)
	if err != nil || !restored {
		t.Fatalf("Pod 重建后应从 Secret 成功恢复身份: %v %v", restored, err)
	}
	_, _, _, loaded, err := LoadNodeState(rebornDir)
	if err != nil || loaded.NodeID != "node-1" || loaded.Serial != "11" {
		t.Fatalf("恢复后的身份不匹配: %+v %v", loaded, err)
	}
	// 再次同步走 Update 路径同样幂等成功。
	if err := SyncStateToSecret(ctx, client, "yumme-system", "yumme-worker-identity", rebornDir); err != nil {
		t.Fatalf("更新已存在 Secret 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rebornDir, StateKeyFile)); err != nil {
		t.Fatalf("状态私钥文件应存在: %v", err)
	}
}
