// origin is a fake backend to try the proxy against. It is slow on purpose
// (300ms by default) so a cache HIT is visibly faster than a MISS.
//
//	go run ./cmd/origin                        # :9000
//	go run ./cmd/origin -addr :9001 -name B    # a second origin
//
// Special paths:
//
//	/private   sends Cache-Control: private  (the proxy must not store it)
//	/login     sends Set-Cookie              (the proxy must not store it)
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"
)

func main() {
	addr := flag.String("addr", ":9000", "listen address")
	name := flag.String("name", "A", "origin name, printed in every response")
	delay := flag.Duration("delay", 300*time.Millisecond, "pretend work time per request")
	flag.Parse()

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(*delay)
		switch r.URL.Path {
		case "/private":
			w.Header().Set("Cache-Control", "private")
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "secret-of-" + r.RemoteAddr})
		}
		log.Printf("%s %s from %s (X-Forwarded-For: %q)", r.Method, r.URL.RequestURI(), r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
		fmt.Fprintf(w, "origin %s: %s %s at %s\n", *name, r.Method, r.URL.RequestURI(), time.Now().Format("15:04:05.000"))
	})

	log.Printf("origin %s on %s (delay %s)", *name, *addr, *delay)
	log.Fatal(http.ListenAndServe(*addr, nil))
}
