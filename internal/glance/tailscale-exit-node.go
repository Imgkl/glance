package glance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
)

type exitNodeConfig struct {
	Container string `yaml:"container"`
	Origin    string `yaml:"origin"`
	APIKey    string `yaml:"api-key"`
}

var exitNodeContainerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func (c exitNodeConfig) validate() error {
	if !exitNodeContainerName.MatchString(c.Container) {
		return errors.New("invalid Docker container name")
	}
	u, err := url.Parse(c.Origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || c.Origin != u.Scheme+"://"+u.Host {
		return errors.New("origin must be the dashboard scheme and host, including any port, without a path")
	}
	return nil
}

type exitNodeState struct {
	Advertised bool   `json:"advertised"`
	Status     string `json:"status"`
}

type exitNodeController struct {
	exec   func(context.Context, ...string) ([]byte, error)
	routes func(context.Context, string) (exitNodeRoutes, error)
	mu     sync.Mutex // keep writes and their readback together
}

type exitNodeRoutes struct {
	Advertised []string `json:"advertisedRoutes"`
	Enabled    []string `json:"enabledRoutes"`
}

func exitRoutesPresent(routes []string) bool {
	return slices.Contains(routes, "0.0.0.0/0") && slices.Contains(routes, "::/0")
}

func (c *exitNodeController) readLocal(ctx context.Context) (string, bool, error) {
	var status struct {
		BackendState string
		Self         struct{ ID string }
	}
	var prefs struct{ AdvertiseRoutes []string }
	b, err := c.exec(ctx, "/usr/local/bin/tailscale", "status", "--json", "--peers=false")
	if err != nil || json.Unmarshal(b, &status) != nil || status.BackendState != "Running" || status.Self.ID == "" {
		return "", false, errors.New("Tailscale is not running or its status is unavailable")
	}
	b, err = c.exec(ctx, "/usr/local/bin/tailscale", "debug", "prefs")
	if err != nil || json.Unmarshal(b, &prefs) != nil {
		return "", false, errors.New("Tailscale route preferences are unavailable")
	}
	return status.Self.ID, exitRoutesPresent(prefs.AdvertiseRoutes), nil
}

func (c *exitNodeController) control(ctx context.Context, desired *bool) (exitNodeState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	nodeID, advertised, err := c.readLocal(ctx)
	if err != nil {
		return exitNodeState{}, err
	}
	if desired != nil && advertised != *desired {
		if _, err := c.exec(ctx, "/usr/local/bin/tailscale", "set", "--advertise-exit-node="+strconv.FormatBool(*desired)); err != nil {
			return exitNodeState{}, errors.New("could not change the Tailscale exit-node setting")
		}
		verifiedID, verified, err := c.readLocal(ctx)
		if err != nil || verifiedID != nodeID || verified != *desired {
			return exitNodeState{}, errors.New("could not verify the new Tailscale setting")
		}
		advertised = verified
	}
	if !advertised {
		return exitNodeState{Status: "off"}, nil
	}
	state := exitNodeState{Advertised: true, Status: "approval-unknown"}
	if routes, err := c.routes(ctx, nodeID); err == nil {
		switch {
		case !exitRoutesPresent(routes.Advertised):
			state.Status = "syncing"
		case !exitRoutesPresent(routes.Enabled):
			state.Status = "awaiting-approval"
		default:
			state.Status = "available"
		}
	}
	return state, nil
}

func (a *application) registerExitNode(mux *http.ServeMux) {
	cfg := a.Config.Server.TailscaleExitNode
	if cfg == nil {
		return
	}
	docker := newExitNodeDocker(cfg.Container)
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	ctrl := &exitNodeController{exec: docker.exec, routes: func(ctx context.Context, id string) (exitNodeRoutes, error) {
		var routes exitNodeRoutes
		if cfg.APIKey == "" {
			return routes, errors.New("no Tailscale API key configured")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.tailscale.com/api/v2/device/"+url.PathEscape(id)+"/routes", nil)
		if err != nil {
			return routes, err
		}
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		err = exitNodeJSON(client, req, &routes)
		return routes, err
	}}
	u, _ := url.Parse(cfg.Origin) // already validated with the rest of the config
	handler := a.exitNodeHandler(ctrl, cfg.Origin, u.Host)
	mux.HandleFunc("GET /api/tailscale/exit-node", handler)
	mux.HandleFunc("POST /api/tailscale/exit-node", handler)
}

func (a *application) exitNodeHandler(ctrl *exitNodeController, origin, host string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		fail := func(code int, message string) {
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
		}
		if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
			return
		}
		if r.Host != host || (r.Method == http.MethodPost && r.Header.Get("Origin") != origin) {
			fail(http.StatusForbidden, "Switch to the configured Glance address to manage the exit node.")
			return
		}
		var desired *bool
		if r.Method == http.MethodPost {
			if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "application/json" {
				fail(http.StatusUnsupportedMediaType, "Expected JSON.")
				return
			}
			var input struct {
				Enabled *bool `json:"enabled"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
			dec.DisallowUnknownFields()
			if dec.Decode(&input) != nil || input.Enabled == nil || dec.Decode(new(any)) != io.EOF {
				fail(http.StatusBadRequest, "Expected one enabled boolean.")
				return
			}
			desired = input.Enabled
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		state, err := ctrl.control(ctx, desired)
		if err != nil {
			fail(http.StatusBadGateway, err.Error())
			return
		}
		_ = json.NewEncoder(w).Encode(state)
	}
}

func exitNodeJSON(client *http.Client, req *http.Request, dst any) error {
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("unexpected HTTP status %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(dst)
}
