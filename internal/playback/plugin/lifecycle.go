// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package plugin

import "github.com/dfmpd/dfmpd/internal/pluginprocess"

func (p *Proxy) supervise() {
	defer close(p.cleanupDone)
	p.cleanupErr = pluginprocess.Supervise(p.cmd, p.broken, p.readerDone, p.wait, func(err error) {
		p.fail(unavailable(err.Error()))
	}, p.reap)
}

func (p *Proxy) reap() {
	p.waitErr = p.cmd.Wait()
	close(p.wait)
}
