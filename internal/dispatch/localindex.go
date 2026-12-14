package dispatch

import (
	"time"

	"github.com/jflowers/gh-hud/internal/ghws"
)

// localIndex is the hub's ghws index: the start's (Options.LocalIndex),
// rescanned through Options.Rediscover once it is remoteIndexTTL old, like
// a remote machine's. Without this a checkout ghws adds to the hub after
// start (a repo newly listed in an org's .ghws.toml) stays out of
// placement, upkeep and the workspaces view until gh-hud restarts, while
// the workers' copies show up within a minute. A failed or empty rescan
// keeps the last good index. The rescan reads the local disk only, so it
// runs inline; localMu makes concurrent callers share one.
func (d *Dispatcher) localIndex() *ghws.Index {
	o := d.o()
	if o.Rediscover == nil {
		return o.LocalIndex
	}
	d.localMu.Lock()
	defer d.localMu.Unlock()
	if time.Since(d.local.at) < remoteIndexTTL {
		return d.local.ix
	}
	if ix, err := o.Rediscover(); err == nil && ix != nil {
		d.local.ix = ix.Fleet(o.Orgs)
	}
	d.local.at = time.Now()
	return d.local.ix
}

// localDirs are the hub's checkout dirs whose opencode sessions are
// listed: Options.Dirs (the start's), or with Rediscover set, ix's
// checkouts, so a checkout added since start is listed too.
func (d *Dispatcher) localDirs(ix *ghws.Index) []string {
	o := d.o()
	if o.Rediscover == nil || ix == nil {
		return o.Dirs
	}
	cos := ix.Checkouts()
	dirs := make([]string, 0, len(cos))
	for _, co := range cos {
		dirs = append(dirs, co.Dir)
	}
	return dirs
}
