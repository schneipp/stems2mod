// Command stems2mod-gui starts the stems2mod user interface in the web
// browser. It runs a server on this computer only (127.0.0.1); nothing is
// uploaded anywhere.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"stems2mod/internal/gui"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "address to listen on (port 0 = any free port)")
	noBrowser := flag.Bool("no-browser", false, "do not open the browser")
	flag.Parse()

	dir, err := os.MkdirTemp("", "stems2mod-gui-")
	check(err)
	defer os.RemoveAll(dir)
	ln, err := net.Listen("tcp", *addr)
	check(err)
	url := "http://" + ln.Addr().String() + "/"
	fmt.Println("stems2mod is running at", url)
	fmt.Println("Work files:", filepath.Clean(dir))
	fmt.Println("Close this window or press Ctrl+C to quit.")
	if !*noBrowser {
		openBrowser(url)
	}
	srv := &http.Server{Handler: gui.New(dir).Handler()}
	go func() {
		// Clean up the work files on Ctrl+C or when the window closes.
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		<-sig
		srv.Close()
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "stems2mod-gui:", err)
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		fmt.Println("Open this address in your browser:", url)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "stems2mod-gui:", err)
		os.Exit(1)
	}
}
