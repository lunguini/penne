package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp"
)

// A language server's log in a tab, its files and lines as links: a page of
// lines as a failed commit's output is (output.go), which follows the log
// while its end is in view.

const serverLogTab = "\x00server.log"

type serverLog struct {
	svc  *languageService
	name string
	page *outputPage
}

// openLogHere shows the log of the current file's server, else of the first
// that runs.
func (s *State) openLogHere(fx flatte.Effects[State]) {
	here := s.servicesHere()
	if len(here) == 0 {
		s.notice = "No language server is running"
		return
	}
	s.openServerLog(here[0], fx)
}

func (s *State) serverLogItem() flatte.MenuItem {
	item := s.commandItem(mServerLog)
	item.Disabled = len(s.servicesHere()) == 0
	return item
}

func (s *State) openServerLog(svc *languageService, fx flatte.Effects[State]) {
	s.dropServerLog()
	s.serverLog = serverLog{svc: svc, name: filepath.Base(svc.server), page: &outputPage{}}
	svc.service.WatchLog(true)
	s.openTab(serverLogTab, true, fx)
	s.focus.Select(int(PaneEditor))
	s.readServerLog(fx)
}

func (s *State) dropServerLog() {
	if svc := s.serverLog.svc; svc != nil {
		svc.service.WatchLog(false)
	}
	s.serverLog = serverLog{}
}

// followServerLog reads the log again when it is svc's that shows.
func (s *State) followServerLog(svc *languageService, fx flatte.Effects[State]) {
	if s.serverLog.svc == svc {
		s.readServerLog(fx)
	}
}

func (s *State) readServerLog(fx flatte.Effects[State]) {
	svc := s.serverLog.svc
	service, top, style := svc.service, svc.key.root, codeStyle{tabs: s.tabStops()}
	flatte.Latest(fx, "lsp.log", func(context.Context) (*outputPage, error) {
		return newOutputPage(logLines(service.Log(), style), top), nil
	},
		func(s *State, page *outputPage, err error) {
			if err != nil || s.serverLog.svc != svc {
				return
			}
			was, rows := s.serverLog.page, max(s.editorRows, 1)
			if was.pos >= len(was.lines)-rows {
				page.pos = max(len(page.lines)-rows, 0)
				page.list.Select(max(len(page.lines)-1, 0))
			} else {
				page.pos = min(was.pos, max(len(page.lines)-1, 0))
				page.list.Select(min(was.list.Cursor(), max(len(page.lines)-1, 0)))
			}
			s.serverLog.page = page
		})
}

// logLines is a log as lines of text: each with its time, and what kind it
// is when it is an error or a warning; a message's other lines under it.
func logLines(log []lsp.LogLine, style codeStyle) []string {
	var out []string
	for _, l := range log {
		kind := map[lsp.Severity]string{lsp.SeverityError: "error: ", lsp.SeverityWarning: "warning: "}[l.Severity]
		for i, line := range outputLines(l.Text, style) {
			if i == 0 {
				out = append(out, l.At.Format(time.TimeOnly)+"  "+kind+line)
			} else {
				out = append(out, strings.Repeat(" ", len(time.TimeOnly)+2)+line)
			}
		}
	}
	return out
}
