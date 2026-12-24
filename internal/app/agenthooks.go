package app

import (
	"context"
	"slices"
	"strconv"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
)

// hookStatus is whether Penne's hook is in an agent's settings.
type hookStatus struct {
	installed bool // for some event
	outdated  bool // but not for every event Penne now listens to
	checked   bool // the settings have been read
}

// hookStatusOf is agent k's hook status (Claude Code's lives in the
// pane's own fields, which came first).
func (a *agentState) hookStatusOf(k agent.Kind) hookStatus {
	if k == agent.Claude {
		return hookStatus{installed: a.installed, outdated: a.outdated, checked: a.checked}
	}
	return a.others[k]
}

func (a *agentState) setHookStatus(k agent.Kind, h hookStatus) {
	if k == agent.Claude {
		a.installed, a.outdated, a.checked = h.installed, h.outdated, h.checked
		return
	}
	if a.others == nil {
		a.others = map[agent.Kind]hookStatus{}
	}
	a.others[k] = h
}

// anyConnected reports an agent with Penne's hook installed.
func (a *agentState) anyConnected() bool {
	for _, ad := range agent.Adapters {
		if a.hookStatusOf(ad.Kind).installed {
			return true
		}
	}
	return false
}

// hooksPath is the file holding agent k's hooks.
func (s *State) hooksPath(k agent.Kind) (string, error) {
	if k == agent.Claude {
		return s.deps.settingsPath()
	}
	return s.deps.agentHooksPath(k)
}

// checkHooks reads, off the loop, whether Penne's hook is in each agent's
// settings.
func (s *State) checkHooks(fx flatte.Effects[State]) {
	for _, ad := range agent.Adapters {
		path, perr := s.hooksPath(ad.Kind)
		flatte.Go(fx, "agents.check."+string(ad.Kind),
			func(context.Context) ([2]bool, error) {
				if perr != nil {
					return [2]bool{}, perr
				}
				some, all, err := ad.Installed(path)
				return [2]bool{some, all}, err
			},
			func(s *State, has [2]bool, err error) {
				ok := err == nil && has[0]
				s.agents.setHookStatus(ad.Kind, hookStatus{installed: ok, outdated: ok && !has[1], checked: true})
			})
	}
}

// agentMenuIDs are the Agents menu's items for the agents after Claude
// Code (whose item came first, with a Disconnect item of its own).
var agentMenuIDs = map[agent.Kind]string{agent.Codex: mConnectCodex, agent.Gemini: mConnectGemini}

// agentMenuItem is it labelled by agent k's hook status.
func (s *State) agentMenuItem(k agent.Kind, it flatte.MenuItem) flatte.MenuItem {
	name := agent.AdapterOf(k).Name
	it.Disabled = s.agents.url == ""
	switch h := s.agents.hookStatusOf(k); {
	case h.outdated:
		it.Label = "Update " + name + " Connection…"
	case h.installed:
		it.Label = "Disconnect " + name
	}
	return it
}

// toggleAgent is an agent's Agents menu item: connect it, update its
// hook, or disconnect it.
func (s *State) toggleAgent(k agent.Kind, fx flatte.Effects[State]) {
	if h := s.agents.hookStatusOf(k); h.installed && !h.outdated {
		s.disconnectAgent(k, fx)
		return
	}
	s.connectAgent(k, fx)
}

// connectAgent asks before adding Penne's hook to agent k's settings
// (Agents ▸ Connect …), then adds it.
func (s *State) connectAgent(k agent.Kind, fx flatte.Effects[State]) {
	ad := agent.AdapterOf(k)
	path, err := s.hooksPath(k)
	if err != nil {
		s.notice = "Could not find " + ad.Name + "'s settings: " + err.Error()
		return
	}
	title, ok := "Show "+ad.Name+" sessions in Penne?", "Connect"
	if s.agents.hookStatusOf(k).outdated {
		title, ok = "Update Penne's connection to "+ad.Name+"?", "Update"
	}
	msg := "Penne will add a hook to " + s.tildePath(path) + " for " + strconv.Itoa(len(ad.Events)) + " " + ad.Name +
		" events. It reports a session's state to Penne only when " + ad.Program + " runs in a Penne terminal, and does nothing elsewhere. The current file is kept as " +
		ad.FileName() + ".penne-backup; Disconnect removes the hook."
	if k == agent.Claude {
		msg += "\n\nWhen a session asks for permission you can answer in Penne or in its terminal, whichever comes first."
	}
	if ad.Review != "" {
		msg += "\n\n" + ad.Review
	}
	flatte.Alert(fx, "agents.connect", flatte.AlertDialog{Title: title, Message: msg, Buttons: []string{ok, "Cancel"}},
		func(s *State, button int, err error) {
			if err != nil || button != 0 {
				return
			}
			s.setHooks(k, true, path, fx)
		})
}

// pickAgent asks which agent to connect (Connect Another Agent…): those
// not connected yet, Claude Code's last as it has a link of its own.
func (s *State) pickAgent(fx flatte.Effects[State]) {
	var kinds []agent.Kind
	var names []string
	for _, ad := range slices.Concat(agent.Adapters[1:], agent.Adapters[:1]) {
		if h := s.agents.hookStatusOf(ad.Kind); !h.installed || h.outdated {
			kinds, names = append(kinds, ad.Kind), append(names, ad.Name)
		}
	}
	if len(kinds) == 0 {
		s.notice = "Every agent Penne knows is connected"
		return
	}
	flatte.Alert(fx, "agents.pick", flatte.AlertDialog{
		Title:   "Connect which agent?",
		Message: "Penne shows the sessions of each agent it is connected to, with their exact state, when the agent runs in a Penne terminal.",
		Buttons: append(names, "Cancel"),
	}, func(s *State, button int, err error) {
		if err != nil || button < 0 || button >= len(kinds) {
			return
		}
		s.connectAgent(kinds[button], fx)
	})
}

// setHooks installs or removes agent k's hook off the loop.
func (s *State) setHooks(k agent.Kind, on bool, path string, fx flatte.Effects[State]) {
	ad := agent.AdapterOf(k)
	flatte.Go(fx, "agents.install."+string(k),
		func(context.Context) (struct{}, error) {
			if on {
				return struct{}{}, ad.Install(path)
			}
			return struct{}{}, ad.Uninstall(path)
		},
		func(s *State, _ struct{}, err error) {
			switch {
			case err != nil:
				s.notice = ad.Name + " settings not changed: " + err.Error()
			case on:
				s.agents.setHookStatus(k, hookStatus{installed: true, checked: true})
				s.notice = "Connected: " + ad.Program + " sessions in Penne's terminals show under Agents (new terminals)"
				if ad.Review != "" {
					s.notice = "Connected " + ad.Name + ". " + ad.Review
				}
			default:
				s.agents.setHookStatus(k, hookStatus{checked: true})
				s.notice = "Disconnected " + ad.Name
			}
		})
}

// disconnectAgent removes Penne's hook from agent k's settings.
func (s *State) disconnectAgent(k agent.Kind, fx flatte.Effects[State]) {
	path, err := s.hooksPath(k)
	if err != nil {
		s.notice = err.Error()
		return
	}
	s.setHooks(k, false, path, fx)
}
