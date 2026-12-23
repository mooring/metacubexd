import { describe, expect, it } from 'vitest'
import { createManagedEndpointCheck } from '~/utils/managedEndpoint'

const state = {
  status: 'running' as const,
  externalController: '0.0.0.0:9090',
  secret: 's3cret',
}

const check = () => createManagedEndpointCheck(async () => state)

describe('createManagedEndpointCheck', () => {
  it('accepts the managed kernel reached via loopback', async () => {
    await expect(
      check()({ url: 'http://127.0.0.1:9090', secret: 's3cret' }),
    ).resolves.toBe(true)
  })

  it('accepts the managed kernel reached via the machine LAN IP, whatever the page origin', async () => {
    await expect(
      check()({ url: 'http://192.168.50.110:9090', secret: 's3cret' }),
    ).resolves.toBe(true)
  })

  it('accepts the same-origin mxserver kernel proxy endpoint', async () => {
    await expect(
      check()({
        url: `${window.location.origin}/api/kernel`,
        secret: 's3cret',
      }),
    ).resolves.toBe(true)
  })

  it('rejects a public remote endpoint even with the managed secret', async () => {
    await expect(
      check()({ url: 'http://remote.example.invalid:9090', secret: 's3cret' }),
    ).resolves.toBe(false)
  })

  it('rejects a wrong secret', async () => {
    await expect(
      check()({ url: 'http://127.0.0.1:9090', secret: 'other' }),
    ).resolves.toBe(false)
  })

  it('rejects a different port', async () => {
    await expect(
      check()({ url: 'http://127.0.0.1:9097', secret: 's3cret' }),
    ).resolves.toBe(false)
  })

  it('rejects when the kernel state cannot be read', async () => {
    const failing = createManagedEndpointCheck(async () => {
      throw new Error('down')
    })
    await expect(
      failing({ url: 'http://127.0.0.1:9090', secret: 's3cret' }),
    ).resolves.toBe(false)
  })
})
