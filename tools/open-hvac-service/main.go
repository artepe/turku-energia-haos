// Open HVAC Service is a local service tool for NIBE and Thermia heat pumps.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

const version = "0.1.0"

// A fixed port lets the browser remember the connection settings.
const defaultAddr = "127.0.0.1:48502"

func main() {
	addr := flag.String("addr", defaultAddr, "paikallinen kuunteluosoite")
	noBrowser := flag.Bool("no-browser", false, "älä avaa selainta, tulosta osoite")
	flag.Parse()

	host, _, err := net.SplitHostPort(*addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		fatal(fmt.Errorf("osoitteen pitää olla paikallinen, esim. 127.0.0.1:0"))
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil && *addr == defaultAddr { // another copy is running
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		fatal(err)
	}
	srv := newServer(ln.Addr().String())
	url := "http://" + ln.Addr().String() + "/?t=" + srv.token
	if *noBrowser {
		fmt.Println(url)
	} else {
		if err := openWindow(url); err != nil {
			fatal(err)
		}
		// Quit when the window has been closed.
		go func() {
			srv.waitIdle(60*time.Second, 15*time.Second)
			srv.closeSession()
			os.Exit(0)
		}()
	}
	log.Fatal((&http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}).Serve(ln))
}

func fatal(err error) {
	showError("Open HVAC Service ei käynnistynyt: " + err.Error())
	os.Exit(1)
}
