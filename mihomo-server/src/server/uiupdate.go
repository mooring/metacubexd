package server

import (
	"mxserver/src/uiupdate"
	"mxserver/src/util"
	"net/http"
	"sync"
)

// In-place dashboard UI update: mxserver downloads the fork's own
// published UI bundle (GitHub Release) and swaps it into UIDir
// while running — no repack/reinstall on Windows, macOS or Linux.

var uiUpdateMu sync.Mutex

func (s *Server) uiUpdater() *uiupdate.Updater {
	return &uiupdate.Updater{UIDir: s.cfg.UIDir}
}

func (s *Server) handleUIUpdateCheck(w http.ResponseWriter, r *http.Request) {
	st, err := s.uiUpdater().Check()
	if err != nil {
		util.WriteErr(w, http.StatusBadGateway, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleUIUpdate(w http.ResponseWriter, r *http.Request) {
	uiUpdateMu.Lock()
	defer uiUpdateMu.Unlock()
	version, err := s.uiUpdater().Update()
	if err != nil {
		util.WriteErr(w, http.StatusBadGateway, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, map[string]string{"version": version})
}
