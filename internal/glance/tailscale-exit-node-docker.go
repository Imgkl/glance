package glance

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
)

// Use the same socket as the Docker widget. No Docker CLI or new mount is needed.
// Only the exit-node controller can call this adapter; request data never supplies argv.
type exitNodeDocker struct {
	container string
	client    *http.Client
}

func newExitNodeDocker(container string) exitNodeDocker {
	return exitNodeDocker{container, &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/docker.sock")
	}}}}
}

func (d exitNodeDocker) exec(ctx context.Context, argv ...string) ([]byte, error) {
	request := func(method, path string, input any) *http.Request {
		var body io.Reader
		if input != nil {
			b, _ := json.Marshal(input) // caller only supplies JSON literals and argv
			body = bytes.NewReader(b)
		}
		r, _ := http.NewRequestWithContext(ctx, method, "http://docker"+path, body)
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		return r
	}
	var created struct{ ID string }
	if err := exitNodeJSON(d.client, request(http.MethodPost, "/containers/"+url.PathEscape(d.container)+"/exec", map[string]any{
		"Cmd": argv, "AttachStdout": true, "AttachStderr": true, "Tty": false,
	}), &created); err != nil || created.ID == "" {
		return nil, errors.New("Docker exec creation failed")
	}
	path := "/exec/" + url.PathEscape(created.ID)
	res, err := d.client.Do(request(http.MethodPost, path+"/start", map[string]bool{"Detach": false, "Tty": false}))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Docker exec start returned HTTP %d", res.StatusCode)
	}
	stdout, err := readExitNodeExecOutput(res.Body)
	if err != nil {
		return nil, err
	}
	var result struct {
		Running  bool
		ExitCode *int
	}
	if err := exitNodeJSON(d.client, request(http.MethodGet, path+"/json", nil), &result); err != nil || result.Running || result.ExitCode == nil || *result.ExitCode != 0 {
		return nil, errors.New("Tailscale command did not exit successfully")
	}
	return stdout, nil
}

// Docker's non-TTY output stream has 8-byte headers: stream id, 3 bytes
// padding, and a big-endian payload size. Keep stdout only and bound all output.
func readExitNodeExecOutput(body io.Reader) ([]byte, error) {
	const limit = 1 << 20
	remaining := limit
	var stdout bytes.Buffer
	var header [8]byte
	for {
		if _, err := io.ReadFull(body, header[:]); err != nil {
			if err == io.EOF {
				return stdout.Bytes(), nil
			}
			return nil, err
		}
		size := int64(binary.BigEndian.Uint32(header[4:]))
		if size > int64(remaining) {
			return nil, errors.New("Docker exec output exceeded limit")
		}
		remaining -= int(size)
		var dst io.Writer = io.Discard
		if header[0] == 1 {
			dst = &stdout
		}
		if _, err := io.CopyN(dst, body, size); err != nil {
			return nil, err
		}
	}
}
