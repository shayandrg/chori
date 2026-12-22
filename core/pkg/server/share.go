package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.ExportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	var mainNode *model.ConfigNode
	if !req.Direct {
		uri := strings.TrimSpace(req.MainConfigURI)
		if uri == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing exit config"})
			return
		}
		parsed, reason, ok := parser.ParseURI(uri)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid exit config: " + reason})
			return
		}
		mainNode = &parsed
	}

	xrayJSON, remark, note, err := xraywrap.BuildExportXrayJSON(req.Hop, mainNode, req.Direct, req.DNSServer, req.Label)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	var shareURI string
	if req.Direct {
		nodeForURI := req.Hop
		if strings.TrimSpace(remark) != "" {
			nodeForURI.Remark = remark
		}
		if u, uErr := xraywrap.BuildShareURI(nodeForURI); uErr == nil {
			shareURI = u
		}
	}

	writeJSON(w, http.StatusOK, model.ExportResult{
		Remark:   remark,
		ShareURI: shareURI,
		XrayJSON: xrayJSON,
		Note:     note,
	})
}
