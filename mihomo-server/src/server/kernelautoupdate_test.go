package server

import "testing"

func TestKernelAutoUpdateTogglePersistence(t *testing.T) {
	s := &Server{cfg: Config{DataDir: t.TempDir()}}
	if !s.loadAutoUpdate().Enabled {
		t.Fatal("auto-update should default on")
	}
	if err := s.saveAutoUpdateEnabled(false); err != nil {
		t.Fatal(err)
	}
	if s.loadAutoUpdate().Enabled {
		t.Fatal("saved off toggle not honored")
	}
	t.Setenv("MX_KERNEL_AUTOUPDATE", "off")
	if err := s.saveAutoUpdateEnabled(true); err != nil {
		t.Fatal(err)
	}
	if s.loadAutoUpdate().Enabled {
		t.Fatal("env off must win over saved on")
	}
}
