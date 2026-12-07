package apiserver

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/kbats183/simple-rtmp-restreamer/pkg/api"
	"github.com/kbats183/simple-rtmp-restreamer/pkg/registry"
)

type streamRouter struct {
	r        chi.Router
	registry registry.Registry
}

func newStreamsRouter(router chi.Router, registry registry.Registry) *streamRouter {
	return &streamRouter{
		r:        router,
		registry: registry,
	}
}

func (router *streamRouter) Routes() {
	router.r.Route("/api/streams", func(r chi.Router) {
		r.Use(ContentTypeJSON)
		r.Get("/", router.getStreams())
		r.Get("/{id}", router.getStreamByID())
		r.Get("/-/status", router.getStreamsInfo())
		r.Post("/", router.createStream())
		r.Delete("/{id}", router.deleteBankByID())
		r.Get("/{id}/status", router.getStreamStatusByID())
		r.Put("/{id}/webhooks", router.setWebhooks())
		r.Post("/{id}/targets", router.addStreamTargetByStreamID())
		r.Delete("/{id}/targets", router.deleteStreamTargetByStreamID())
	})
}

func (router *streamRouter) setWebhooks() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var urls []string
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&urls); err != nil || urls == nil {
			JSONError(w, "Expected an array of webhook URLs", http.StatusBadRequest)
			return
		}
		if err := router.registry.SetWebhooks(chi.URLParam(r, "id"), urls); err != nil {
			handleErrors(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (router *streamRouter) getStreams() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		streams, err := router.registry.GetStreams()
		if err != nil {
			handleErrors(w, err)
			return
		}
		if err := json.NewEncoder(w).Encode(streams); err != nil {
			handleErrors(w, err)
			return
		}
	}
}

func (router *streamRouter) getStreamByID() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		stream, err := router.registry.GetStream(id)
		if err != nil {
			handleErrors(w, err)
			return
		}
		if err := json.NewEncoder(w).Encode(stream); err != nil {
			handleErrors(w, err)
			return
		}
	}
}

func (router *streamRouter) createStream() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var stream registry.ExternalStream
		if err := json.NewDecoder(r.Body).Decode(&stream); err != nil {
			handleErrors(w, err)
			return
		}
		err := router.registry.Update(&stream)
		if err != nil {
			handleErrors(w, err)
			return
		}
	}
}

func (router *streamRouter) deleteBankByID() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := router.registry.DeleteStream(chi.URLParam(r, "id"))
		if err != nil {
			handleErrors(w, err)
			return
		}
	}
}

func (router *streamRouter) getStreamStatusByID() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status, err := router.registry.GetStatus(chi.URLParam(r, "id"))
		if err != nil {
			handleErrors(w, err)
			return
		}
		if err := json.NewEncoder(w).Encode(status); err != nil {
			handleErrors(w, err)
			return
		}
	}
}

func (router *streamRouter) addStreamTargetByStreamID() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var targetInfo registry.PushTarget
		if err := json.NewDecoder(r.Body).Decode(&targetInfo); err != nil {
			handleErrors(w, err)
			return
		}
		target, err := url.Parse(targetInfo.URL)
		if err != nil {
			handleErrors(w, err)
			return
		}

		err = router.registry.AddStreamTarget(chi.URLParam(r, "id"), (*api.PushTargetURL)(target), targetInfo.Name)
		if err != nil {
			handleErrors(w, err)
			return
		}
	}
}

func (router *streamRouter) deleteStreamTargetByStreamID() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var targetInfo DeleteTargetInfo
		if err := json.NewDecoder(r.Body).Decode(&targetInfo); err != nil {
			handleErrors(w, err)
			return
		}

		err := router.registry.DeleteStreamTarget(chi.URLParam(r, "id"), targetInfo.Target)
		if err != nil {
			handleErrors(w, err)
			return
		}
	}
}

func (router *streamRouter) getStreamsInfo() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		streams, err := router.registry.GetStreamsStatus()
		if err != nil {
			handleErrors(w, err)
			return
		}
		if err := json.NewEncoder(w).Encode(streams); err != nil {
			handleErrors(w, err)
			return
		}
	}
}

type ErrorResponse struct {
	Error string `json:"error"`
}

func JSONError(w http.ResponseWriter, message string, code int) {
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(ErrorResponse{message}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func handleErrors(w http.ResponseWriter, err error) {
	if errors.Is(err, registry.ErrInvalidWebhooks) {
		JSONError(w, err.Error(), http.StatusBadRequest)
		return
	}
	const logFormat = "fatal: %+v\n"
	if strings.Contains(err.Error(), "connection refused") {
		log.Printf(logFormat, err)
		JSONError(w, "DB_CONNECTION_FAIL", http.StatusServiceUnavailable)
		return
	}
	if err.Error() == http.StatusText(http.StatusBadRequest) {
		log.Printf(logFormat, err)
		JSONError(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch err.(type) {
	case registry.StreamNotFoundError:
		JSONError(w, err.Error(), http.StatusNotFound)
	default:
		log.Printf(logFormat, err)
		JSONError(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}
