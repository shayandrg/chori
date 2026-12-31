package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/assist"
	"github.com/choriconnect/chori-core/pkg/diag"
	"github.com/choriconnect/chori-core/pkg/engine"
	"github.com/choriconnect/chori-core/pkg/server"
	"github.com/choriconnect/chori-core/pkg/sysproxy"
	"github.com/choriconnect/chori-core/pkg/tun"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address for local control API")
	watchStdin := flag.Bool("watch-stdin", false, "exit cleanly when stdin closes (parent GUI exited)")
	unblock := flag.Bool("unblock", false, "give apps their network back after a crash in VPN mode, then exit")
	clean := flag.Bool("clean", false, "undo every change to the system before chori is uninstalled, then exit")
	askFirewall := flag.Bool(tun.AskFirewallFlag, false, "make Windows Firewall ask about chori-core, until stdin closes")
	flag.Parse()
	if *askFirewall {
		if err := tun.WaitForFirewallAnswer(os.Stdin); err != nil {
			os.Exit(1)
		}
		return
	}
	if *clean {
		if err := errors.Join(sysproxy.New().Clear(), tun.RemoveTraces()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *unblock {
		mgr := tun.New()
		if !mgr.Blocked() {
			return
		}
		if err := mgr.Teardown(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if err := diag.OpenLog(); err != nil {
		applog.Logf("no log file: %v", err)
	}
	applog.Logf("======== chori-core started, process %d", os.Getpid())
	defer applog.Logf("chori-core stopped")
	log.SetOutput(io.MultiWriter(applog.Writer{}, os.Stderr))
	eng := engine.New()
	var closeOnce sync.Once
	safeClose := func() {
		closeOnce.Do(func() {
			eng.Close()
		})
	}
	defer safeClose()
	dumpOnDisconnect(eng)

	if err := assist.Serve(engine.RulesWithHelpers); err != nil {
		fmt.Fprintf(os.Stderr, "rules for apps will not work in VPN mode: %v\n", err)
	}
	srv, err := server.Start(eng, *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start server: %v\n", err)
		os.Exit(1)
	}
	defer srv.Close()

	watchDiagTrigger(eng)

	readyPayload, _ := json.Marshal(map[string]interface{}{
		"port":  srv.Port(),
		"token": srv.Token,
		"addr":  srv.Addr,
	})
	fmt.Printf("CHORI_READY %s\n", readyPayload)
	_ = os.Stdout.Sync()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	ctrlDone := make(chan struct{})
	registerShutdownHook(func() {
		safeClose()
		select {
		case <-ctrlDone:
		default:
			close(ctrlDone)
		}
	})

	stdinClosed := make(chan struct{})
	if *watchStdin {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			close(stdinClosed)
		}()
	}

	died := false
	select {
	case sig := <-sigCh:
		// Updating the Linux package stops the VPN service with SIGTERM.
		died = sig == syscall.SIGTERM && !sessionEnding()
	case <-stdinClosed:
		// The app disconnects before it quits, so otherwise it has crashed.
		died = !sessionEnding()
	case <-ctrlDone:
	}
	go exitAnyway(eng)
	dumpOnQuit(eng)
	if died && !eng.Released() {
		closeOnce.Do(eng.Abandon)
	}
	safeClose()
}

// exitAnyway ends a core that hangs while it stops. On Linux it would keep the
// VPN device, and no later session could start.
func exitAnyway(eng *engine.Engine) {
	time.Sleep(6 * time.Second)
	if eng.Released() {
		_ = eng.EndBlock()
	}
	os.Exit(1)
}
