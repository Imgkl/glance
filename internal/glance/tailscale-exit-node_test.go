package glance

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestExitNodeControl(t *testing.T) {
	ctx := context.Background()
	local := []string{"192.168.0.0/24"}
	var writes [][]string
	remote := exitNodeRoutes{}
	var routeError error
	controller := exitNodeController{
		exec: func(_ context.Context, argv ...string) ([]byte, error) {
			switch argv[1] {
			case "status":
				return []byte(`{"BackendState":"Running","Self":{"ID":"local-node"}}`), nil
			case "debug":
				return json.Marshal(map[string]any{"AdvertiseRoutes": local})
			case "set":
				writes = append(writes, argv)
				if argv[2] == "--advertise-exit-node=true" {
					local = append(local[:1:1], "0.0.0.0/0", "::/0")
				} else {
					local = local[:1:1]
				}
				return nil, nil
			default:
				t.Fatalf("unexpected command: %v", argv)
				return nil, nil
			}
		},
		routes: func(_ context.Context, id string) (exitNodeRoutes, error) {
			if id != "local-node" {
				t.Fatalf("wrong node: %s", id)
			}
			return remote, routeError
		},
	}
	assert := func(want string, desired *bool) {
		t.Helper()
		state, err := controller.control(ctx, desired)
		if err != nil || state.Status != want || state.Advertised != (want != "off") {
			t.Fatalf("state %+v, err %v; want %q", state, err, want)
		}
	}
	on, off := true, false
	assert("off", nil)
	assert("syncing", &on)
	remote.Advertised = local
	assert("awaiting-approval", nil)
	remote.Enabled = local
	assert("available", &on)
	routeError = errors.New("token expired")
	assert("approval-unknown", nil)
	assert("off", &off)
	want := [][]string{{"/usr/local/bin/tailscale", "set", "--advertise-exit-node=true"}, {"/usr/local/bin/tailscale", "set", "--advertise-exit-node=false"}}
	if !reflect.DeepEqual(writes, want) || !reflect.DeepEqual(local, []string{"192.168.0.0/24"}) {
		t.Fatalf("writes=%v, local=%v", writes, local)
	}
}

func TestExitNodeRejectsInvalidWrites(t *testing.T) {
	a := &application{}
	ctrl := &exitNodeController{exec: func(context.Context, ...string) ([]byte, error) {
		t.Error("invalid request reached Docker")
		return nil, errors.New("unexpected")
	}}
	h := a.exitNodeHandler(ctrl, "http://glance.test:1011", "glance.test:1011")
	for _, tc := range []struct {
		host, origin, contentType, body string
		status                          int
	}{
		{"glance.test:1011", "https://other.test", "application/json", `{"enabled":true}`, 403},
		{"glance.test:1011", "", "application/json", `{"enabled":true}`, 403},
		{"other.test", "http://glance.test:1011", "application/json", `{"enabled":true}`, 403},
		{"glance.test:1011", "http://glance.test:1011", "text/plain", `{"enabled":true}`, 415},
		{"glance.test:1011", "http://glance.test:1011", "application/json", `{"enabled":null}`, 400},
		{"glance.test:1011", "http://glance.test:1011", "application/json", `{"enabled":true,"device":"other"}`, 400},
		{"glance.test:1011", "http://glance.test:1011", "application/json", `{"enabled":true} {}`, 400},
	} {
		r := httptest.NewRequest(http.MethodPost, "http://"+tc.host+"/api/tailscale/exit-node", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.contentType)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != tc.status {
			t.Errorf("%+v: got %d, body %s", tc, w.Code, w.Body.String())
		}
	}
	a.RequiresAuth = true
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodGet, "http://glance.test:1011/api/tailscale/exit-node", nil))
	if w.Code != 401 {
		t.Fatalf("missing session got %d", w.Code)
	}
}

func TestExitNodeExecStream(t *testing.T) {
	var blob bytes.Buffer
	for _, frame := range []struct {
		id   byte
		text string
	}{{1, "first"}, {2, "ignore"}, {1, "second"}} {
		var header [8]byte
		header[0] = frame.id
		binary.BigEndian.PutUint32(header[4:], uint32(len(frame.text)))
		blob.Write(header[:])
		blob.WriteString(frame.text)
	}
	out, err := readExitNodeExecOutput(&blob)
	if string(out) != "firstsecond" || err != nil {
		t.Fatalf("out %q, err %v", out, err)
	}
}
