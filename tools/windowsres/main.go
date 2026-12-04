// windowsres writes only reproducible resources; it does not require rc.exe,
// windres, the Wails CLI, or a system-wide installation of another tool.
package main

import (
	"fmt"
	"os"

	"github.com/tc-hib/winres"
)

func main() {
	if err := generate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate() error {
	file, err := os.Open("src-tauri/icons/icon.ico")
	if err != nil {
		return err
	}
	defer file.Close()
	icon, err := winres.LoadICO(file)
	if err != nil {
		return err
	}
	resources := winres.ResourceSet{}
	if err := resources.SetIcon(winres.ID(3), icon); err != nil {
		return err
	}
	resources.SetManifest(winres.AppManifest{
		Identity:    winres.AssemblyIdentity{Name: "FunShell", Version: [4]uint16{0, 1, 0, 0}},
		Description: "FunShell", Compatibility: winres.Win10AndAbove,
		DPIAwareness: winres.DPIPerMonitorV2, LongPathAware: true, UseCommonControlsV6: true,
	})
	output, err := os.Create("funshell_windows_amd64.syso")
	if err != nil {
		return err
	}
	if err := resources.WriteObject(output, winres.ArchAMD64); err != nil {
		output.Close()
		return err
	}
	return output.Close()
}
