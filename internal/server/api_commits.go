package server

import (
	"net/http"

	"github.com/EstebanForge/pi-couch/internal/pi"
)

// apiCommits lists the commits this session's tool results reported,
// git's own "[branch hash] subject" lines. The Changes history uses
// them to badge the commits the session produced. Badge limits worth
// knowing: the hash is git's printed short form, so a rebase or
// force-push that rewrites it drops the badge, and one session that
// works several repos badges its lines in every one of their logs.
func (a *app) apiCommits(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if _, ok := a.idx.Meta(key); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	commits, err := a.idx.CommitRefs(key)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "readfail"})
		return
	}
	if commits == nil {
		commits = []pi.CommitRef{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"commits": commits})
}
