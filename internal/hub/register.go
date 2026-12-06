package hub

import (
	"context"
	"slices"
	"time"
)

// registerEvery is how often the hub checks herdr has every machine:
// a failed `herdr machine add` (the machine was off) gets another go.
const registerEvery = 10 * time.Minute

// registerMachines saves in herdr the machines it lacks, saying what it
// did: each machine added, and each failure once until it changes.
func (h *Hub) registerMachines(ctx context.Context) {
	if !h.ownsDispatch() {
		return
	}
	added, failed, err := h.opts.RegisterMachines(ctx, h.Config())
	if ctx.Err() != nil {
		return
	}
	say := func(key, text string) {
		if h.regSaid[key] == text {
			return
		}
		h.regSaid[key] = text
		if text != "" {
			h.emit(Event{Kind: EventNotice, Text: text})
		}
	}
	if err != nil {
		say("", "herdr: can't check the saved machines: "+err.Error())
		return
	}
	say("", "")
	for _, name := range added {
		h.regSaid[name] = ""
		h.emit(Event{Kind: EventNotice, Text: "herdr: saved " + name + " from [[machines]]; it can take agents"})
	}
	names := make([]string, 0, len(failed))
	for name := range failed {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		say(name, "herdr: couldn't save "+name+": "+failed[name].Error()+" (retrying every "+registerEvery.String()+")")
	}
	if len(added) > 0 && h.opts.Dispatcher != nil {
		poke(h.agentsReq) // its slots show up now, not on the next pass
	}
}
