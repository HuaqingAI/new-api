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
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { AgentPlatformResourceType } from '../api'
import { AgentPlatformShell } from '../index'

const originalAuth = useAuthStore.getState().auth
const resourceCollections = {
  mcp: { path: 'mcps', query: 'mcps', tab: 'MCP' },
  skill: { path: 'skills', query: 'skills', tab: 'Skills' },
  knowledge: { path: 'knowledge-bases', query: 'knowledge', tab: 'Knowledge' },
  agent: { path: 'agents', query: 'agents', tab: 'Agents' },
} as const
let client: QueryClient

beforeEach(() => {
  client = createAppQueryClient()
  client.setDefaultOptions({
    queries: { retry: false, staleTime: Infinity },
  })
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'admin', role: ROLE.ADMIN },
    },
  })
  vi.spyOn(toast, 'success').mockImplementation(() => 'success')
  vi.spyOn(toast, 'error').mockImplementation(() => 'error')
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState({ auth: originalAuth })
})

async function openResourceEditor(
  type: AgentPlatformResourceType,
  fromDetails = false
) {
  const collection = resourceCollections[type]
  const endpoint = `/api/agent-platform/${collection.path}`
  const detailRequest = { error: null as Error | null }
  let resource = {
    id: 1,
    resource_id: 'res_test',
    resource_type: type,
    display_name: 'Test resource',
    description: 'Original description',
    avatar: '',
    owner_user_id: 1,
    status: 'draft',
    latest_version: '',
    tenant_id: 0,
    created_at: 1717113600,
    updated_at: 1717113600,
    config: { mcpServers: { test: { command: 'original-command' } } },
    file_name: 'original.zip',
    sha256: 'original-hash',
    size_bytes: 128,
    external_knowledge_id: 'knowledge_test',
    cli_type: 'opencode' as const,
    categories: ['customer_service'],
  }
  for (const entry of Object.values(resourceCollections)) {
    client.setQueryData(['agent-platform', entry.query, 'summary'], {
      success: true,
      data: {
        items: entry === collection ? [resource] : [],
        total: entry === collection ? 1 : 0,
        page: 1,
        page_size: 100,
      },
    })
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === `${endpoint}/res_test`) {
      if (detailRequest.error) throw detailRequest.error
      return { data: { success: true, data: resource } }
    }
    if (url === endpoint) {
      return {
        data: {
          success: true,
          data: { items: [resource], total: 1, page: 1, page_size: 100 },
        },
      }
    }
    if (url === `${endpoint}/res_test/versions`) {
      return { data: { success: true, data: { items: [] } } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  vi.spyOn(api, 'put').mockImplementation(async (_url, payload) => {
    resource = { ...resource, ...(payload as Partial<typeof resource>) }
    const {
      config: _config,
      file_name: _fileName,
      sha256: _sha256,
      ...summary
    } = resource
    return { data: { success: true, data: summary } }
  })
  const upload = vi.spyOn(api, 'post').mockImplementation(async () => {
    resource = {
      ...resource,
      file_name: 'replacement.zip',
      sha256: 'replacement-hash',
    }
    return { data: { success: true, data: resource } }
  })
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
  await user.click(screen.getByRole('tab', { name: collection.tab }))
  if (fromDetails) {
    await user.click(screen.getByRole('button', { name: 'Details' }))
    const sheet = await screen.findByRole('dialog', { name: 'Test resource' })
    await within(sheet).findByText('Original description')
    await user.click(within(sheet).getByRole('button', { name: 'Edit' }))
  } else {
    await user.click(screen.getByRole('button', { name: 'Edit' }))
  }
  const editor = await screen.findByRole('dialog', { name: /^Edit / })
  const description = within(editor).getByPlaceholderText(
    'Describe the resource purpose'
  )
  await user.clear(description)
  await user.type(description, 'Updated description')
  return { user, editor, upload, endpoint, detailRequest }
}

describe('resource update', () => {
  it.each<AgentPlatformResourceType>(['mcp', 'skill', 'agent', 'knowledge'])(
    'saves %s directly from the list and shows refreshed details without an error',
    async (type) => {
      const { user, editor } = await openResourceEditor(type)
      await user.click(
        within(editor).getByRole('button', { name: 'Save changes' })
      )

      const sheet = await screen.findByRole('dialog', { name: 'Test resource' })
      expect(toast.error).not.toHaveBeenCalled()
      expect(
        await within(sheet).findByText('Updated description')
      ).toBeVisible()
      expect(toast.success).toHaveBeenCalledWith('Resource updated')
    }
  )

  it('refreshes the existing details when editing the selected resource', async () => {
    const { user, editor } = await openResourceEditor('mcp', true)
    await user.click(
      within(editor).getByRole('button', { name: 'Save changes' })
    )

    const sheet = await screen.findByRole('dialog', { name: 'Test resource' })
    expect(await within(sheet).findByText('Updated description')).toBeVisible()
    expect(within(sheet).getByText(/original-command/)).toBeVisible()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('shows the replacement Skill package details after uploading during an edit', async () => {
    const { user, editor, upload, endpoint } = await openResourceEditor('skill')
    const input = editor.querySelector<HTMLInputElement>('input[type="file"]')
    expect(input).not.toBeNull()
    await user.upload(
      input as HTMLInputElement,
      new File(['zip'], 'replacement.zip')
    )
    await user.click(
      within(editor).getByRole('button', { name: 'Save changes' })
    )

    const sheet = await screen.findByRole('dialog', { name: 'Test resource' })
    expect(await within(sheet).findByText('replacement.zip')).toBeVisible()
    expect(within(sheet).getByText('replacement-hash')).toBeVisible()
    expect(upload).toHaveBeenCalledWith(
      `${endpoint}/res_test/package`,
      expect.any(FormData)
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('still reports a real detail request failure after a successful save', async () => {
    const { user, editor, detailRequest } = await openResourceEditor(
      'mcp',
      true
    )
    detailRequest.error = new Error('Detail service unavailable')
    await user.click(
      within(editor).getByRole('button', { name: 'Save changes' })
    )

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('Detail service unavailable')
    )
    expect(toast.success).toHaveBeenCalledWith('Resource updated')
  })
})
