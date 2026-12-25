package fleet

// Static IP holds (jflowers/gh-hud#603). A worker with fleet_static_ipv4
// in the dotfiles' Ansible inventory has its address set on the host by
// site.yml. A range that changes that block for a machine can't be
// rolled out over ssh: the new address takes effect partway through the
// run, the session drops, and the run fails with the machine half moved.
// So the probe holds such a machine instead of draining it. The rest of
// the fleet goes on; the held machine waits for a person, who moves it by
// hand (a second address first, or from the console; jflowers/dotfiles#171)
// and then presses r twice in the fleet view, or runs `gh-hud rollout
// retry-held` (RetryHeld), which lets the same change through.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/jflowers/gh-hud/internal/config"
)

// inventoryPath is the dotfiles' Ansible inventory.
const inventoryPath = "ansible/inventory.yml"

// staticIPv4 is a host's fleet_static_ipv4 block.
type staticIPv4 struct {
	Interface string
	MAC       string
	Address   string
}

// parseStatics reads each host's fleet_static_ipv4 out of an inventory:
// groups hold hosts (name to vars) and children (more groups).
func parseStatics(data []byte) (map[string]staticIPv4, error) {
	var top map[string]any
	if err := yaml.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	out := map[string]staticIPv4{}
	var walk func(group any)
	walk = func(group any) {
		g, _ := group.(map[string]any)
		hosts, _ := g["hosts"].(map[string]any)
		for name, vars := range hosts {
			v, _ := vars.(map[string]any)
			s, ok := v["fleet_static_ipv4"].(map[string]any)
			if !ok {
				continue
			}
			str := func(k string) string {
				if s[k] == nil {
					return ""
				}
				return fmt.Sprint(s[k])
			}
			out[name] = staticIPv4{Interface: str("interface"), MAC: strings.ToLower(str("mac")), Address: str("address")}
		}
		children, _ := g["children"].(map[string]any)
		for _, child := range children {
			walk(child)
		}
	}
	for _, group := range top {
		walk(group)
	}
	return out, nil
}

// staticChange says how the host's static IPv4 changes from before to
// after, "" when it doesn't.
func staticChange(before, after map[string]staticIPv4, host string) string {
	o, hadOld := before[host]
	n, hasNew := after[host]
	switch {
	case !hadOld && !hasNew, hadOld && hasNew && o == n:
		return ""
	case !hadOld:
		return "static IP set to " + n.Address
	case !hasNew:
		return "static IP removed (was " + o.Address + ")"
	case o.Address != n.Address:
		return "static IP " + o.Address + " → " + n.Address
	case o.Interface != n.Interface:
		return "static IP interface " + o.Interface + " → " + n.Interface
	default:
		return "static IP MAC " + o.MAC + " → " + n.MAC
	}
}

// staticIPCheckNeeded says whether the range could move the machine's
// static IP and so needs the inventory read: the machine applied a
// commit, the range runs Ansible against it, and the probe's comparison
// doesn't clear it. A clean ahead comparison that touches nothing but
// code can't move an address; an unreadable, truncated, divergent or
// inventory-touching one might, so it reads as needed (fail closed). A
// machine that never applied has nothing to compare (a new host's first
// site.yml is run by hand), and with Ansible off nothing sets the
// address, so neither needs the read.
func (c *Coordinator) staticIPCheckNeeded(applied, ansibleWhy string, cmp Comparison, cmpErr error) bool {
	if c.opts.Config.Ansible == config.FleetAnsibleOff || ansibleWhy == "" || applied == "" {
		return false
	}
	if cmpErr == nil && cmp.Status == "ahead" && !cmp.Truncated && !slices.Contains(cmp.Files, inventoryPath) {
		return false
	}
	return true
}

// staticsAt reads each host's fleet_static_ipv4 block out of the
// inventory at ref. No inventory at that commit means no static IPs, so
// it reads as none; any other failure is returned, because guessing here
// could cut the machine off (fail closed).
func (c *Coordinator) staticsAt(ctx context.Context, ref string) (map[string]staticIPv4, error) {
	data, err := c.opts.GH.FileAt(ctx, c.opts.Config.Repo, ref, inventoryPath)
	if err != nil {
		if notFound(err) {
			return nil, nil // no inventory at that commit: no static IPs
		}
		return nil, err
	}
	return parseStatics(data)
}

// holdReason says why rolling the machine from applied to target needs a
// person, or "" when it doesn't: the range changes the machine's
// fleet_static_ipv4, or the inventory can't be read to tell. cmp is the
// probe's applied...target comparison. Only a range that runs Ansible can
// move the address, and a machine that never applied has nothing to
// compare (a new host's first site.yml is run by hand).
func (c *Coordinator) holdReason(ctx context.Context, name, applied, target, ansibleWhy string, cmp Comparison, cmpErr error) string {
	if !c.staticIPCheckNeeded(applied, ansibleWhy, cmp, cmpErr) {
		return ""
	}
	// applied comes from the machine's fleet-apply --status: only a full
	// commit SHA goes to GitHub as a ref. A target that isn't one fails the
	// machine in doAnsible before anything runs (SC-002), so leave it there.
	if !fullSHA(target) {
		return ""
	}
	if !fullSHA(applied) {
		return "can't check its static IP: " + applied + " is not a full commit SHA"
	}
	before, err := c.staticsAt(ctx, applied)
	if err != nil {
		return "can't read " + inventoryPath + " at " + shortSHA(applied) + " to check its static IP: " + err.Error()
	}
	after, err := c.staticsAt(ctx, target)
	if err != nil {
		return "can't read " + inventoryPath + " at " + shortSHA(target) + " to check its static IP: " + err.Error()
	}
	return staticChange(before, after, name)
}

// notFound is GitHub's answer for a path that isn't at the ref: gh api
// says "Not Found (HTTP 404)".
func notFound(err error) bool {
	return strings.Contains(err.Error(), "HTTP 404")
}

// holdLocked holds the machine for why and tells the person, once per
// change: a new commit on top of an unmoved machine holds it again
// without a second notice.
func (c *Coordinator) holdLocked(ms *machineState, why string) {
	ms.State = StateHeld
	ms.Held = why
	ms.LastErr = why
	if ms.HoldNotified != why {
		ms.HoldNotified = why
		title := "fleet: " + ms.Name + " needs you"
		body := fmt.Sprintf("%s: %s. Applying it over ssh would cut the connection partway, so %s is held "+
			"and the rest of the fleet goes on. Move it by hand (a second address first, or from the console; "+
			"jflowers/dotfiles#171), then press r twice in the fleet view (or run `gh-hud rollout retry-held`).",
			ms.Name, why, ms.Name)
		c.notifyLocked(title, body)
		c.announceLocked("held", ms.Name, title, body)
	}
	c.persistLocked()
}
