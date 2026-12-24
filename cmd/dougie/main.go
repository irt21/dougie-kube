// Command dougie serves the dougie-kube webapp.
package main

import (
	"log"
	"net/http"
)

func main() {
	http.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	http.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("dougie-kube placeholder\n")) })
	log.Fatal(http.ListenAndServe(":8080", nil))
}
