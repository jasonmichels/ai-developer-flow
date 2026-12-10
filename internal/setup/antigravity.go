// Antigravity uses the same user configuration directory for its CLI and app.
package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
)

// Only command and args belong to this installation. Antigravity and the user
// can change disabled, env, other servers and top-level settings independently.
type serverLaunch struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func antigravityConfig(path, command string, args []string, previousHash string) ([]byte, string, error) {
	info, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, "", err
	}
	if info != nil && !info.Mode().IsRegular() {
		return nil, "", errors.New("expected a regular configuration file")
	}
	original, err := readOptional(path)
	if err != nil {
		return nil, "", err
	}
	source := original
	if len(bytes.TrimSpace(source)) == 0 {
		source = []byte("{}")
	}
	root, err := configObject(source)
	if err != nil {
		return nil, "", err
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := root["mcpServers"]; ok {
		if servers, err = configObject(raw); err != nil {
			return nil, "", err
		}
	}
	want := serverLaunch{Command: command, Args: args}
	launchJSON, err := json.Marshal(want)
	if err != nil {
		return nil, "", err
	}
	wantHash := hash(launchJSON)
	server := map[string]json.RawMessage{"disabled": json.RawMessage("false")}
	if raw, ok := servers[ServerName]; ok {
		server, err = configObject(raw)
		if err != nil {
			return nil, "", err
		}
		var current serverLaunch
		if json.Unmarshal(server["command"], &current.Command) != nil || json.Unmarshal(server["args"], &current.Args) != nil {
			return nil, "", errors.New("existing workflow MCP server has a different launch configuration and was not overwritten")
		}
		currentJSON, err := json.Marshal(current)
		if err != nil {
			return nil, "", err
		}
		currentHash := hash(currentJSON)
		if currentHash == wantHash {
			return original, wantHash, nil
		}
		if currentHash != previousHash {
			return nil, "", errors.New("existing workflow MCP server command or arguments were customized and were not overwritten")
		}
	}
	// Marshal just the two fields we own before merging into the user's entry.
	// All other fields remain JSON values, including arbitrary-precision numbers.
	if err = json.Unmarshal(launchJSON, &server); err != nil {
		return nil, "", err
	}
	if servers[ServerName], err = json.Marshal(server); err != nil {
		return nil, "", err
	}
	if root["mcpServers"], err = json.Marshal(servers); err != nil {
		return nil, "", err
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, "", err
	}
	out = append(out, '\n')
	if bytes.Contains(original, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return out, wantHash, nil
}

// Reject ambiguous entries at the levels we edit. Unrelated values are kept
// opaque. Never include configuration values in error messages.
func configObject(raw []byte) (map[string]json.RawMessage, error) {
	invalid := errors.New("configuration must contain an unambiguous JSON object")
	if !json.Valid(raw) {
		return nil, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return nil, invalid
	}
	obj := map[string]json.RawMessage{}
	for dec.More() {
		token, err := dec.Token()
		k, ok := token.(string)
		if err != nil || !ok {
			return nil, invalid
		}
		if _, found := obj[k]; found {
			return nil, invalid
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, invalid
		}
		obj[k] = value
	}
	return obj, nil
}
