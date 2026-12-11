//go:build windows

package server

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Windows service support: `mxserver.exe service install` registers
// mxserver as an auto-start service (LocalSystem, so the mihomo
// child can create the TUN device), pointing at the per-user
// install root %AppData%\mxserver where the installer placed
// ui/data/profiles. The setup.exe checkbox drives this; the same
// subcommands work by hand from an elevated prompt.

const (
	serviceName        = "mxserver"
	serviceDisplayName = "mxserver (mihomo control server)"
	serviceDescription = "Serves the MetaCubeXD dashboard and supervises the mihomo kernel."
)

func isWindowsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

type serviceHandler struct{}

func (serviceHandler) Execute(args []string, r <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		run(stop)
		close(done)
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				close(stop)
				<-done
				return false, 0
			}
		case <-done:
			return false, 0
		}
	}
}

func runService() {
	if err := svc.Run(serviceName, serviceHandler{}); err != nil {
		log.Fatalf("service run: %v", err)
	}
}

func handleServiceCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: mxserver service install|uninstall|start|stop|status")
		return 2
	}
	var err error
	switch args[0] {
	case "install":
		err = serviceInstall()
	case "uninstall":
		err = serviceUninstall()
	case "start":
		err = serviceStart()
	case "stop":
		err = serviceStop()
	case "status":
		err = serviceStatus()
	default:
		fmt.Fprintf(os.Stderr, "unknown service command %q\n", args[0])
		return 2
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "service %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

func serviceInstall() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	base := defaultBaseDir("windows", cfgDir)
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to service manager (run elevated): %w", err)
	}
	defer m.Disconnect() //nolint:errcheck
	if s, err := m.OpenService(serviceName); err == nil {
		s.Close() //nolint:errcheck
		fmt.Printf("service %q already installed\n", serviceName)
		return nil
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: serviceDisplayName,
		Description: serviceDescription,
		StartType:   mgr.StartAutomatic,
	}, serviceArgs(base)...)
	if err != nil {
		return err
	}
	defer s.Close() //nolint:errcheck
	// Restart on failure: 5s, 15s, then every 60s.
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 15 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}, 86400)
	fmt.Printf("service %q installed (auto-start, data in %s)\n", serviceName, base)
	return nil
}

func serviceUninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to service manager (run elevated): %w", err)
	}
	defer m.Disconnect() //nolint:errcheck
	s, err := m.OpenService(serviceName)
	if err != nil {
		fmt.Printf("service %q is not installed\n", serviceName)
		return nil
	}
	defer s.Close() //nolint:errcheck
	_, _ = s.Control(svc.Stop)
	for i := 0; i < 50; i++ {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := s.Delete(); err != nil {
		return err
	}
	fmt.Printf("service %q uninstalled\n", serviceName)
	return nil
}

func openService() (*mgr.Mgr, *mgr.Service, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, nil, fmt.Errorf("connect to service manager (run elevated): %w", err)
	}
	s, err := m.OpenService(serviceName)
	if err != nil {
		m.Disconnect() //nolint:errcheck
		return nil, nil, fmt.Errorf("service %q is not installed", serviceName)
	}
	return m, s, nil
}

func serviceStart() error {
	m, s, err := openService()
	if err != nil {
		return err
	}
	defer m.Disconnect() //nolint:errcheck
	defer s.Close()      //nolint:errcheck
	if st, err := s.Query(); err == nil && st.State == svc.Running {
		fmt.Println("service already running")
		return nil
	}
	if err := s.Start(); err != nil {
		return err
	}
	fmt.Println("service started")
	return nil
}

func serviceStop() error {
	m, s, err := openService()
	if err != nil {
		return err
	}
	defer m.Disconnect() //nolint:errcheck
	defer s.Close()      //nolint:errcheck
	st, err := s.Control(svc.Stop)
	if err != nil {
		if q, qerr := s.Query(); qerr == nil && q.State == svc.Stopped {
			fmt.Println("service already stopped")
			return nil
		}
		return err
	}
	for st.State != svc.Stopped {
		time.Sleep(200 * time.Millisecond)
		st, err = s.Query()
		if err != nil {
			return err
		}
	}
	fmt.Println("service stopped")
	return nil
}

func serviceStatus() error {
	m, s, err := openService()
	if err != nil {
		fmt.Println(err)
		return nil
	}
	defer m.Disconnect() //nolint:errcheck
	defer s.Close()      //nolint:errcheck
	st, err := s.Query()
	if err != nil {
		return err
	}
	states := map[svc.State]string{
		svc.Stopped: "stopped", svc.StartPending: "starting",
		svc.StopPending: "stopping", svc.Running: "running",
		svc.ContinuePending: "continuing", svc.PausePending: "pausing",
		svc.Paused: "paused",
	}
	fmt.Printf("service %q: %s\n", serviceName, states[st.State])
	return nil
}
