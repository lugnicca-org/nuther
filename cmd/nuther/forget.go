package main

import (
	"flag"
	"fmt"
	"os"

	"nuther/internal/smartwatch"
)

// runForgetDrive removes a retired drive from the snapshot index so
// watch-smart stops reporting it missing. Its archived snapshots are kept.
func runForgetDrive(args []string) error {
	flags := flag.NewFlagSet("forget-drive", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	storePath := flags.String("store", "", "snapshot store directory (default: <user config dir>/nuther/smart-snapshots)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("usage: nuther forget-drive [--store dir] <serial>")
	}
	if err := resolveStorePath(flags, storePath); err != nil {
		return err
	}

	device, err := smartwatch.NewStore(*storePath).ForgetDevice(flags.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("Forgot drive %s (%s %s, last seen %s); its snapshots are kept.\n",
		device.Key, device.Summary.Model, device.Summary.Device, device.LastSeen.Format("2006-01-02T15:04:05Z07:00"))
	return nil
}
