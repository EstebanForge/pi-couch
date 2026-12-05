package server

import "net/http"

// Pi Couch's own version. The phone reads it from /api/version to show
// which build the server runs; bump it on every deploy-worthy change.
const Version = "20261205.1"

func (a *app) apiVersion(w http.ResponseWriter, _ *http.Request) {
	drv := a.driverName
	if drv == "" {
		drv = "hc"
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": Version, "home": a.home, "driver": drv})
}
