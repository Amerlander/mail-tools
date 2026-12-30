package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"mail-tools/internal/server"
)

// For the options that do before the start what someone would do on the page (--agent, --benutzt): over the same API.

type demoAPI struct {
	port   int
	token  string
	client http.Client
}

func newDemoAPI(port int, token string) *demoAPI {
	return &demoAPI{port, token, http.Client{Timeout: geduld}}
}

// frage sends body as JSON and reads the answer into out (nil: not needed). Any answer but 200 is an error with what the server said.
func (a *demoAPI) frage(method, path string, body, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(method, server.Origin(a.port)+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.AddCookie(server.Cookie(a.port, a.token))
	res, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var antwort json.RawMessage
	if err := json.NewDecoder(res.Body).Decode(&antwort); err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", path, antwort)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(antwort, out)
}
