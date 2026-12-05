package httpapi

import "net/http"

func (s *server) gpuInferenceRoutes(mux *http.ServeMux) {
	const path = "/api/gpu-inference"
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		s.result(w, r, s.app.GPUInference(), nil)
	})
	for pattern, action := range map[string]string{
		"POST " + path + "/check":      "check",
		"POST " + path + "/install":    "install",
		"POST " + path + "/redownload": "redownload",
		"DELETE " + path:               "remove",
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				DeviceID string `json:"deviceId"`
			}
			if action == "install" || action == "redownload" {
				if !decode(w, r, &in) {
					return
				}
				if in.DeviceID == "" {
					writeError(w, 400, "invalid", "A device ID is required.", "deviceId")
					return
				}
			}
			id, err := s.app.StartGPUInference(r.Context(), action, in.DeviceID)
			s.result(w, r, map[string]string{"taskId": id}, err)
		})
	}
}
