// packages/ui/composables/useRootKernel.ts
import type { RootKernelStatus } from '~/types/control'
import { toast } from 'vue-sonner'
import { useControlApi } from './useControlApi'
import { useControlInfo } from './useControlInfo'

// `useI18n` is auto-imported by @nuxtjs/i18n (no explicit import). In unit
// tests it is provided as a global stub via test/setup.ts.
declare function useI18n(): { t: (key: string, named?: object) => string }

// Root kernel mode (capability-gated 'root-kernel', macOS only). mxserver
// runs as the login user and cannot create a TUN device; in root mode the
// kernel is launched as root through ONE fixed-path helper, granted by a
// sudoers line that pins the exact path and the exact three commands
// (start/stop/status) — nothing else. The dashboard never sees or stores
// the user's password: the one-time install happens in Terminal (or via
// `make install-server`), and this composable only flips the mode and
// fetches the specification the dialog shows.
export function useRootKernel() {
  const api = useControlApi()
  const { hasFeature } = useControlInfo()
  const { t } = useI18n()

  const available = computed(() => hasFeature('root-kernel'))

  const status = ref<RootKernelStatus>({
    supported: false,
    enabled: false,
    installed: false,
    helperPath: '',
    sudoersPath: '',
    sudoers: '',
    commands: '',
    paths: { mxserver: '', mihomo: '', dataDir: '', helper: '' },
    detections: {
      layout: false,
      helperFile: false,
      grant: false,
      enabled: false,
      kernelRoot: false,
      helperKernel: false,
    },
  })
  const busy = ref(false)

  const load = async () => {
    busy.value = true
    try {
      status.value = await api.getRootKernel()
    } catch (e) {
      toast.error(t('rootKernelLoadFailed'), {
        description: e instanceof Error ? e.message : String(e),
      })
    } finally {
      busy.value = false
    }
  }

  // Flip the mode. Returns the fresh status, or null on failure (the
  // toast already carries the reason; the caller re-syncs its toggle
  // from the last known status).
  const setEnabled = async (enabled: boolean) => {
    busy.value = true
    try {
      status.value = await api.setRootKernel(enabled)
      toast.success(
        t(enabled ? 'rootKernelEnableSuccess' : 'rootKernelDisableSuccess'),
      )
      return status.value
    } catch (e) {
      toast.error(
        t(enabled ? 'rootKernelEnableFailed' : 'rootKernelDisableFailed'),
        {
          description: e instanceof Error ? e.message : String(e),
        },
      )
      return null
    } finally {
      busy.value = false
    }
  }

  return { available, status, busy, load, setEnabled }
}
