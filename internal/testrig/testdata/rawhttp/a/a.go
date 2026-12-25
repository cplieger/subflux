// Package a builds raw HTTP clients, for TestRawHTTPChecker.
package a

import "net/http"

var client = &http.Client{}
var transport = http.DefaultTransport

func Fetch(url string) (*http.Response, error) {
	_, _ = client, transport
	return http.Get(url)
}
