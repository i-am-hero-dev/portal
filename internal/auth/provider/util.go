package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const loginTimeout = 10 * time.Second

var loginHTTP = &http.Client{Timeout: loginTimeout}

func decodeJSON(r io.Reader, v any) error {
	return json.NewDecoder(r).Decode(v)
}
