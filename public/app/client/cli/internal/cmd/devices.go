package cmd

import (
	"fmt"
	"sort"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) devicesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "devices",
		Aliases: []string{"device"},
		Short:   "Manage device access",
		Args:    cobra.MaximumNArgs(1),
		RunE:    func(*cobra.Command, []string) error { return a.runDevicesList("", false) },
	}
	var mine bool
	listCmd := &cobra.Command{
		Use:   "list [person]",
		Short: "List active devices",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			person := ""
			if len(args) > 0 {
				person = args[0]
			}
			return a.runDevicesList(person, mine)
		},
	}
	listCmd.Flags().BoolVar(&mine, "mine", false, "show only your own authorized devices")
	cmd.AddCommand(listCmd)
	return cmd
}

func (a *app) runDevicesList(person string, mine bool) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	userID := ""
	if person != "" {
		user := g.FindUser(person)
		if user == nil {
			return fmt.Errorf("Person not found")
		}
		userID = user.ID
	} else if mine {
		userID = s.auth.UserID
	}

	devices := g.OrgUserDevices()
	if userID != "" {
		filtered := devices[:0]
		for _, device := range devices {
			if device.UserID == userID {
				filtered = append(filtered, device)
			}
		}
		devices = filtered
	}
	if len(devices) == 0 {
		return fmt.Errorf("No authorized devices.")
	}
	sort.SliceStable(devices, func(i, j int) bool {
		aUser := g.OrgUser(devices[i].UserID)
		bUser := g.OrgUser(devices[j].UserID)
		return deviceSortKey(aUser) < deviceSortKey(bUser)
	})

	table := &clitable.Table{
		Head: []clitable.Cell{
			{Content: "Person"}, {Content: "Device"}, {Content: "Authorized At"},
		},
	}
	out := make([]cliout.Object, 0, len(devices))
	for _, device := range devices {
		user := g.OrgUser(device.UserID)
		if user == nil {
			continue
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: user.FirstName + " " + user.LastName},
			{Content: device.Name},
			{Content: time.UnixMilli(device.CreatedAt).UTC().Format("2006-01-02T15:04:05.000Z")},
		})
		out = append(out, cliout.Object{
			{Key: "id", Value: device.ID},
			{Key: "userId", Value: device.UserID},
			{Key: "createdAt", Value: device.CreatedAt},
			{Key: "userEmail", Value: user.Email},
		})
	}

	a.line(table.String())
	return a.writeOut(cliout.Object{{Key: "devices", Value: out}})
}

func deviceSortKey(user *coreproc.Obj) string {
	if user == nil {
		return ", "
	}
	return user.LastName + ", " + user.FirstName
}
