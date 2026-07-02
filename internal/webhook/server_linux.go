//go:build !windows

package webhook

import "fmt"

// selectFolderDialog 在 Linux 上不支持文件夹选择对话框
func selectFolderDialog() (string, error) {
	return "", fmt.Errorf("文件夹选择对话框仅在 Windows 上可用，请直接在 Web 界面输入路径")
}
