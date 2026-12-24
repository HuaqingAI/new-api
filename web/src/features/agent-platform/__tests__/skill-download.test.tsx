/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClientProvider, type QueryClient } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { AgentPlatformShell } from '../index'

const originalAuth = useAuthStore.getState().auth
const originalAdapter = api.defaults.adapter
const endpoint = '/api/agent-platform/skills/res_skill/package/download'
const signedUrl = 'https://artifacts.example.test/skill.zip?signature=temporary'
const skill = {
  id: 1,
  resource_id: 'res_skill',
  resource_type: 'skill',
  display_name: 'Downloadable Skill',
  description: '',
  avatar: '',
  owner_user_id: 1,
  status: 'published',
  latest_version: '',
  tenant_id: 0,
  created_at: 1717113600,
  updated_at: 1717113600,
  file_name: 'skill.zip',
}
let client: QueryClient
let requests: InternalAxiosRequestConfig[]
let downloads: { href: string; filename: string }[]
let downloadStatus: number
let downloadResponse: {
  success: boolean
  message?: string
  data?: { url?: string }
}
let downloadGate: Promise<void> | undefined

beforeEach(() => {
  client = createAppQueryClient()
  client.setDefaultOptions({ queries: { retry: false, staleTime: Infinity } })
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'admin', role: ROLE.ADMIN },
      accessToken: 'test-access-token',
    },
  })
  requests = []
  downloads = []
  downloadStatus = 200
  downloadResponse = { success: true, data: { url: signedUrl } }
  downloadGate = undefined
  api.defaults.adapter = async (config) => {
    requests.push(config)
    if (config.url === endpoint) {
      await downloadGate
      const response = {
        data: downloadResponse,
        status: downloadStatus,
        statusText: downloadStatus === 200 ? 'OK' : 'Forbidden',
        headers: {},
        config,
      }
      if (downloadStatus !== 200) {
        throw new AxiosError(
          'Request failed',
          'ERR_BAD_REQUEST',
          config,
          undefined,
          response
        )
      }
      return response
    }
    if (config.url === '/api/agent-platform/skills/res_skill') {
      return {
        data: { success: true, data: skill },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    }
    throw new Error(`Unexpected request ${config.url}`)
  }
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
    this: HTMLAnchorElement
  ) {
    downloads.push({ href: this.href, filename: this.download })
  })
  vi.spyOn(toast, 'error').mockReturnValue('error')
})

afterEach(() => {
  cleanup()
  client.clear()
  api.defaults.adapter = originalAdapter
  useAuthStore.setState({ auth: originalAuth })
})

async function openSkillDetails() {
  for (const collection of ['mcps', 'skills', 'knowledge', 'agents']) {
    client.setQueryData(['agent-platform', collection, 'summary'], {
      success: true,
      data: {
        items: collection === 'skills' ? [skill] : [],
        total: collection === 'skills' ? 1 : 0,
        page: 1,
        page_size: 100,
      },
    })
  }
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory(),
  })
  render(
    <RouterContextProvider router={router}>
      <QueryClientProvider client={client}>
        <AgentPlatformShell />
      </QueryClientProvider>
    </RouterContextProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Skills' }))
  await user.click(screen.getByRole('button', { name: 'Details' }))
  const sheet = await screen.findByRole('dialog', { name: skill.display_name })
  const button = await within(sheet).findByRole('button', {
    name: 'Download package',
  })
  return { user, button }
}

describe('Skill package download', () => {
  it('requests the signed URL with the current Bearer token before downloading', async () => {
    const { user, button } = await openSkillDetails()
    await user.click(button)

    await waitFor(() =>
      expect(downloads).toEqual([{ href: signedUrl, filename: 'skill.zip' }])
    )
    const request = requests.find((config) => config.url === endpoint)
    expect(request?.headers.get('Authorization')).toBe(
      'Bearer test-access-token'
    )
    expect(request?.params).toEqual({ redirect: false })
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('disables duplicate downloads while the signed URL request is pending', async () => {
    let release: (() => void) | undefined
    downloadGate = new Promise<void>((resolve) => {
      release = resolve
    })
    const { user, button } = await openSkillDetails()
    await user.click(button)

    await waitFor(() => expect(button).toBeDisabled())
    await user.click(button)
    expect(requests.filter((config) => config.url === endpoint)).toHaveLength(1)
    expect(downloads).toEqual([])
    release?.()
    await waitFor(() => expect(downloads).toHaveLength(1))
    await waitFor(() => expect(button).toBeEnabled())
  })

  it.each([200, 403])(
    'shows a %s download rejection without navigating',
    async (status) => {
      downloadStatus = status
      downloadResponse = {
        success: false,
        message: 'Skill package access denied',
      }
      const { user, button } = await openSkillDetails()
      await user.click(button)

      await waitFor(() =>
        expect(toast.error).toHaveBeenCalledWith('Skill package access denied')
      )
      expect(downloads).toEqual([])
      expect(button).toBeEnabled()
    }
  )

  it('reports a missing signed URL instead of downloading the API response', async () => {
    downloadResponse = { success: true }
    const { user, button } = await openSkillDetails()
    await user.click(button)

    await waitFor(() => expect(toast.error).toHaveBeenCalled())
    expect(downloads).toEqual([])
    expect(button).toBeEnabled()
  })
})
