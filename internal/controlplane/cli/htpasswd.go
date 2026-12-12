package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/bcrypt"
)

// newAdminHtpasswdCommand 生成 CNCF registry:2 兼容的 bcrypt htpasswd 行，
// 供容器化内置仓库初始化时复用 yumme-server 镜像，无需额外拉取 httpd 镜像。
func newAdminHtpasswdCommand() *cobra.Command {
	var username string
	var passwordStdin bool
	cmd := &cobra.Command{
		Use:   "htpasswd",
		Short: "生成兼容内置私有镜像仓库的 bcrypt htpasswd 条目",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			username = strings.TrimSpace(username)
			if username == "" || strings.ContainsAny(username, ":\r\n") {
				return errors.New("用户名不能为空且不能包含冒号或换行")
			}
			if !passwordStdin {
				return errors.New("必须使用 --password-stdin 从标准输入读取密码，避免命令行泄露")
			}
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			password := strings.TrimRight(line, "\r\n")
			if password == "" {
				return errors.New("密码不能为空")
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s:%s\n", username, string(hash))
			return err
		},
	}
	cmd.Flags().StringVar(&username, "username", "", "仓库认证用户名")
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, "从标准输入读取密码")
	_ = cmd.MarkFlagRequired("username")
	return cmd
}
