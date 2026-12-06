// Command canteen serves the NCL configuration workbench: a single web page
// for lossless editing, line diffing, default comparison and patch export.
package main

import (
	"flag"
	"log"
	"net/http"

	"canteen/web"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	flag.Parse()
	srv := web.NewServer(web.StaticFS())
	log.Printf("NCL workbench listening on http://localhost%s", *addr)
	if err := http.ListenAndServe(*addr, srv); err != nil {
		log.Fatal(err)
	}
}
