package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// do calls one studio action on a standalone node: raytube do raytube.videos --channel rt1...
// Values parse as JSON when they can (numbers, true/false, arrays), else as strings.
func do(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: raytube do ACTION [--key value ...] [--json '{...}'] [--studio URL] [--data DIR]")
	}
	action := args[0]
	if !strings.HasPrefix(action, "raytube.") {
		action = "raytube." + action
	}
	in := map[string]any{}
	studio, data, token := os.Getenv("RAYTUBE_STUDIO"), os.Getenv("RAYTUBE_DATA"), os.Getenv("RAYTUBE_TOKEN")
	for i := 1; i < len(args); i++ {
		k, ok := strings.CutPrefix(args[i], "--")
		if !ok {
			return fmt.Errorf("unexpected %q", args[i])
		}
		v := "true"
		if eq := strings.IndexByte(k, '='); eq >= 0 {
			k, v = k[:eq], k[eq+1:]
		} else if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			i++
			v = args[i]
		}
		switch k {
		case "studio":
			studio = v
		case "data":
			data = v
		case "token":
			token = v
		case "json":
			if err := json.Unmarshal([]byte(v), &in); err != nil {
				return fmt.Errorf("--json: %v", err)
			}
		default:
			var j any
			if err := json.Unmarshal([]byte(v), &j); err == nil {
				in[strings.ReplaceAll(k, "-", "_")] = j
			} else {
				in[strings.ReplaceAll(k, "-", "_")] = v
			}
		}
	}
	if studio == "" {
		studio = "http://127.0.0.1:8090"
	}
	if token == "" && data != "" {
		b, err := os.ReadFile(filepath.Join(data, "studio.token"))
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(b))
	}
	if token == "" {
		return errors.New("give --data DIR (to read its studio.token) or --token / RAYTUBE_TOKEN")
	}
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(studio, "/")+"/_sol/actions/"+action, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	var pretty bytes.Buffer
	if json.Indent(&pretty, out, "", "  ") == nil {
		out = pretty.Bytes()
	}
	fmt.Println(string(out))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s: %s", action, resp.Status)
	}
	return nil
}
