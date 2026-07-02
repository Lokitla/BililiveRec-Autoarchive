//go:build windows

package webhook

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

// selectFolderDialog 使用 PowerShell 调用文件夹选择对话框
func selectFolderDialog() (string, error) {
	psScript := `
Add-Type -AssemblyName System.Windows.Forms
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = '选择要转码的文件夹'
$dialog.ShowNewFolderButton = $true
$form = New-Object System.Windows.Forms.Form
$form.TopMost = $true
$result = $dialog.ShowDialog($form)
if ($result -eq [System.Windows.Forms.DialogResult]::OK) {
    Write-Host $dialog.SelectedPath
}
$form.Dispose()
`
	cmd := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", psScript)
	hidePowerShellWindow(cmd)

	output, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("执行 PowerShell 失败: %w, stderr: %s", err, string(exitErr.Stderr))
		}
		return "", fmt.Errorf("执行 PowerShell 失败: %w", err)
	}

	result := strings.TrimSpace(string(output))
	result = strings.TrimPrefix(result, "\ufeff")
	return result, nil
}

// hidePowerShellWindow 隐藏 PowerShell 窗口
func hidePowerShellWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
