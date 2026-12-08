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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { AxiosAdapter } from 'axios'
import { StrictMode, type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { departmentRankingQueryKey, getDepartmentUsageRanking } from '../api'
import { useDepartmentUsageRanking } from '../hooks/use-department-usage-ranking'
import type {
  DepartmentUsageRankingItem,
  DepartmentUsageRankingResponse,
} from '../types'

const originalAdapter = api.defaults.adapter

function department(
  id: number,
  parent: number | null,
  hasChildren = false,
  quota = 100
): DepartmentUsageRankingItem {
  return {
    dept_id: id,
    parent_id: parent,
    dept_name: `Department ${id}`,
    has_children: hasChildren,
    status: 1,
    request_count: 1,
    prompt_tokens: 20,
    completion_tokens: 10,
    quota,
    user_count: 1,
  }
}

function response(
  parent: number | null,
  items: DepartmentUsageRankingItem[],
  from = 100,
  version = 'v1'
): DepartmentUsageRankingResponse {
  return {
    tenant_id: 0,
    parent_id: parent,
    from,
    to: 200,
    metric_basis: 'subtree',
    sort_field: 'quota',
    sort_order: 'desc',
    structure_version: version,
    items,
    data_through: 200,
    is_partial: false,
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((accept) => {
    resolve = accept
  })
  return { promise, resolve }
}

function setup(
  initial: {
    from: number
    to: number
    enabled: boolean
    includeCost?: boolean
  } = { from: 100, to: 200, enabled: true },
  gcTime?: number,
  strictMode = false
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime } },
  })
  const wrapper = (props: { children: ReactNode }) => {
    const provider = (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
    return strictMode ? <StrictMode>{provider}</StrictMode> : provider
  }
  return {
    ...renderHook((params) => useDepartmentUsageRanking(params), {
      wrapper,
      initialProps: initial,
    }),
    client,
  }
}

afterEach(() => {
  cleanup()
  api.defaults.adapter = originalAdapter
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('department usage ranking navigation', () => {
  it('exports collapsed descendants in frozen sibling order without expanding the page or refreshing roots', async () => {
    const requests: { parent_id?: number; cost_context_id?: string }[] = []
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const params = config?.params as (typeof requests)[number]
      requests.push(params)
      let items = [
        department(9, null, false, 900),
        department(1, null, true, 800),
      ]
      if (params.parent_id === 1)
        {items = [department(3, 1, true, 700), department(2, 1, false, 600)]}
      if (params.parent_id === 3) items = [department(4, 3, false, 500)]
      return {
        data: {
          success: true,
          data: {
            ...response(params.parent_id ?? null, items),
            items: items.map((item) => ({
              ...item,
              cost_usd: '1.250000',
              cost_status: 'estimated',
            })),
            cost_context: {
              id: 'frozen',
              as_of: 200,
              expires_at: 9999999999,
              timezone: 'Asia/Shanghai',
              algorithm_version: 'daily-resource-quota-v3',
              coverage_status: 'ready',
            },
          },
        },
      }
    })
    const hook = setup({ from: 100, to: 200, enabled: true, includeCost: true })
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    const rootKey = departmentRankingQueryKey({
      from: 100,
      to: 200,
      includeCost: true,
    })
    await act(async () => {
      hook.client.setQueryData(rootKey, hook.client.getQueryData(rootKey), {
        updatedAt: Date.now() - 61_000,
      })
    })
    const visibleRows = hook.result.current.rows
    let rows!: Awaited<ReturnType<typeof hook.result.current.getExportRows>>
    await act(async () => {
      rows = await hook.result.current.getExportRows()
    })
    expect(rows.map((row) => row.dept_id)).toEqual([9, 1, 3, 4, 2])
    expect(rows.map((row) => row.depth)).toEqual([0, 0, 1, 2, 1])
    expect(rows[3].path).toEqual([
      'Department 1',
      'Department 3',
      'Department 4',
    ])
    expect(rows.every((row) => row.cost_usd === '1.250000')).toBe(true)
    expect(requests).toEqual([
      expect.objectContaining({ include_cost: true }),
      expect.objectContaining({ parent_id: 1, cost_context_id: 'frozen' }),
      expect.objectContaining({ parent_id: 3, cost_context_id: 'frozen' }),
    ])
    expect(hook.result.current.rows).toEqual(visibleRows)
    expect(hook.result.current.canCollapseAll).toBe(false)
    await act(async () => {
      await hook.result.current.getExportRows()
    })
    expect(requests).toHaveLength(3)
    hook.client.clear()
  })

  it('rejects the complete export when any collapsed branch fails', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === 9) throw new Error('Branch unavailable')
      const items =
        parent === undefined
          ? [department(1, null, true), department(9, null, true)]
          : [department(2, parent)]
      return { data: { success: true, data: response(parent ?? null, items) } }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    await act(async () => {
      await expect(hook.result.current.getExportRows()).rejects.toThrow(
        'Branch unavailable'
      )
    })
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([1, 9])
    hook.client.clear()
  })

  it.each(['expired', 'structure', 'context'] as const)(
    'rejects an export with a changed %s snapshot without recalculating roots',
    async (failure) => {
      let rootRequests = 0
      vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
        const params = config?.params as { parent_id?: number }
        if (params.parent_id === undefined) rootRequests++
        if (failure === 'expired' && params.parent_id !== undefined) {
          return {
            data: {
              success: false,
              code: 'COST_CONTEXT_EXPIRED',
              message: 'Expired',
            },
          }
        }
        const items =
          params.parent_id === undefined
            ? [department(1, null, true)]
            : [department(2, 1)]
        return {
          data: {
            success: true,
            data: {
              ...response(
                params.parent_id ?? null,
                items,
                100,
                failure === 'structure' && params.parent_id !== undefined
                  ? 'v2'
                  : 'v1'
              ),
              items: items.map((item) => ({
                ...item,
                cost_usd: '1.000000',
                cost_status: 'estimated',
              })),
              cost_context: {
                id:
                  failure === 'context' && params.parent_id !== undefined
                    ? 'new-context'
                    : 'frozen',
                as_of: 200,
                expires_at: 9999999999,
                timezone: 'Asia/Shanghai',
                algorithm_version: 'daily-resource-quota-v3',
                coverage_status: 'ready',
              },
            },
          },
        }
      })
      const hook = setup({
        from: 100,
        to: 200,
        enabled: true,
        includeCost: true,
      })
      await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
      await act(async () => {
        await expect(hook.result.current.getExportRows()).rejects.toThrow(
          failure === 'structure'
            ? 'Department structure changed. Expand departments again.'
            : 'Cost calculation expired. Refresh the usage ranking.'
        )
      })
      expect(rootRequests).toBe(1)
      expect(hook.result.current.costContext?.id).toBe('frozen')
      expect(hook.result.current.rows).toHaveLength(1)
      hook.client.clear()
    }
  )

  it('rejects a repeated department across export branches instead of duplicating or cycling it', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      const items =
        parent === undefined
          ? [department(1, null, true), department(9, null, true)]
          : [department(2, parent)]
      return { data: { success: true, data: response(parent ?? null, items) } }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    await act(async () => {
      await expect(hook.result.current.getExportRows()).rejects.toThrow(
        'Invalid department usage ranking response'
      )
    })
    hook.client.clear()
  })

  it('shares the four-request queue when exporting more than four collapsed branches', async () => {
    const pending = new Map<number, ReturnType<typeof deferred<unknown>>>()
    let active = 0
    let maximum = 0
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        return {
          data: {
            success: true,
            data: response(
              null,
              Array.from({ length: 6 }, (_, index) =>
                department(index + 1, null, true)
              )
            ),
          },
        }
      }
      active++
      maximum = Math.max(maximum, active)
      const request = deferred<unknown>()
      pending.set(parent, request)
      try {
        return await request.promise
      } finally {
        active--
      }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(6))
    let result!: ReturnType<typeof hook.result.current.getExportRows>
    act(() => {
      result = hook.result.current.getExportRows()
    })
    await waitFor(() => expect(pending.size).toBe(4))
    await act(async () => {
      for (const [parent, request] of pending) {
        request.resolve({
          data: {
            success: true,
            data: response(parent, [department(parent + 10, parent)]),
          },
        })
      }
    })
    await waitFor(() => expect(pending.size).toBe(6))
    await act(async () => {
      for (const [parent, request] of pending) {
        request.resolve({
          data: {
            success: true,
            data: response(parent, [department(parent + 10, parent)]),
          },
        })
      }
      expect(await result).toHaveLength(12)
    })
    expect(maximum).toBe(4)
    expect(hook.result.current.rows).toHaveLength(6)
    hook.client.clear()
  })

  it.each(['scope', 'unmount', 'collapse', 'refresh'] as const)(
    'rejects an in-flight export after %s changes its snapshot generation',
    async (change) => {
      const branch = deferred<unknown>()
      let branchRequested = false
      vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
        const params = config?.params as { parent_id?: number; from: number }
        if (params.parent_id !== undefined) {
          branchRequested = true
          return branch.promise
        }
        return {
          data: {
            success: true,
            data: response(null, [department(1, null, true)], params.from),
          },
        }
      })
      const hook = setup()
      await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
      let result!: Promise<unknown>
      act(() => {
        result = hook.result.current.getExportRows().then(
          () => 'exported',
          () => 'rejected'
        )
      })
      await waitFor(() => expect(branchRequested).toBe(true))
      if (change === 'scope')
        {hook.rerender({ from: 101, to: 200, enabled: true })}
      else if (change === 'unmount') hook.unmount()
      else if (change === 'collapse')
        {act(() => hook.result.current.collapseAll())}
      else await act(async () => hook.result.current.refresh())
      await act(async () =>
        branch.resolve({
          data: { success: true, data: response(1, [department(2, 1)]) },
        })
      )
      expect(await result).toBe('rejected')
      hook.client.clear()
    }
  )

  it('uses the root cost context for every branch and gets a new context on refresh', async () => {
    let contexts = 0
    const requests: {
      parent_id?: number
      cost_context_id?: string
      include_cost?: boolean
    }[] = []
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const params = config?.params as (typeof requests)[number]
      requests.push(params)
      const id =
        params.parent_id === undefined
          ? `ctx-${++contexts}`
          : params.cost_context_id
      const data = response(
        params.parent_id ?? null,
        params.parent_id ? [department(2, 1)] : [department(1, null, true)]
      )
      return {
        data: {
          success: true,
          data: {
            ...data,
            items: data.items.map((item) => ({
              ...item,
              cost_usd: '1.000000',
              cost_status: 'estimated',
            })),
            cost_context: {
              id,
              as_of: 200,
              expires_at: 500,
              timezone: 'Asia/Shanghai',
              algorithm_version: 'daily-resource-quota-v1',
              coverage_status: 'unverified',
            },
          },
        },
      }
    })
    const hook = setup({ from: 100, to: 200, enabled: true, includeCost: true })
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
    act(() => hook.result.current.toggle(1))
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    expect(requests[1]).toMatchObject({
      include_cost: true,
      cost_context_id: 'ctx-1',
      parent_id: 1,
    })
    await act(async () => hook.result.current.refresh())
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    expect(hook.result.current.costContext?.id).toBe('ctx-2')
    expect(requests.at(-1)?.cost_context_id).toBe('ctx-2')
    hook.client.clear()
  })

  it('renews an expired cost context once and restores the expanded branch', async () => {
    let contexts = 0
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const params = config?.params as {
        parent_id?: number
        cost_context_id?: string
      }
      if (params.cost_context_id === 'ctx-1') {
        return {
          data: {
            success: false,
            code: 'COST_CONTEXT_EXPIRED',
            message: 'Expired',
          },
        }
      }
      const id =
        params.parent_id === undefined
          ? `ctx-${++contexts}`
          : params.cost_context_id
      const data = response(
        params.parent_id ?? null,
        params.parent_id ? [department(2, 1)] : [department(1, null, true)]
      )
      return {
        data: {
          success: true,
          data: {
            ...data,
            items: data.items.map((item) => ({
              ...item,
              cost_usd: '0.000000',
              cost_status: 'estimated',
            })),
            cost_context: {
              id,
              as_of: 200,
              expires_at: 500,
              timezone: 'Asia/Shanghai',
              algorithm_version: 'daily-resource-quota-v1',
              coverage_status: 'unverified',
            },
          },
        },
      }
    })
    const hook = setup({ from: 100, to: 200, enabled: true, includeCost: true })
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
    act(() => hook.result.current.toggle(1))
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    expect(contexts).toBe(2)
    expect(hook.result.current.costContext?.id).toBe('ctx-2')
    expect(hook.result.current.error).toBeNull()
    hook.client.clear()
  })
  it('reentering after a canceled first mount loads without a manual retry', async () => {
    const firstRequest = deferred<void>()
    const adapter = vi.fn<AxiosAdapter>(async (config) => {
      if (adapter.mock.calls.length === 1) await firstRequest.promise
      return {
        data: {
          success: true,
          message: '',
          data: response(null, [department(1, null, true)]),
        },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    })
    api.defaults.adapter = adapter
    const initial = setup()
    await waitFor(() => expect(adapter).toHaveBeenCalledTimes(1))
    initial.unmount()
    const hook = setup({ from: 100, to: 200, enabled: true }, undefined, true)
    await act(async () => firstRequest.resolve(undefined))

    await waitFor(() => expect(hook.result.current.isLoading).toBe(false))

    expect(hook.result.current.error).toBeNull()
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([1])
    initial.client.clear()
    hook.client.clear()
  })

  it('a replacement branch request succeeds while its canceled predecessor is still settling', async () => {
    const firstRequest = deferred<void>()
    const adapter = vi.fn<AxiosAdapter>(async (config) => {
      if (adapter.mock.calls.length === 1) await firstRequest.promise
      return {
        data: {
          success: true,
          message: '',
          data: response(1, [department(2, 1)]),
        },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    })
    api.defaults.adapter = adapter
    const firstController = new AbortController()
    const first = getDepartmentUsageRanking({
      from: 100,
      to: 200,
      parentId: 1,
      signal: firstController.signal,
    })
    const canceled = expect(first).rejects.toMatchObject({
      code: 'ERR_CANCELED',
    })
    await waitFor(() => expect(adapter).toHaveBeenCalledTimes(1))

    firstController.abort()
    const second = getDepartmentUsageRanking({
      from: 100,
      to: 200,
      parentId: 1,
      signal: new AbortController().signal,
    })
    const replacement = expect(second).resolves.toMatchObject({
      success: true,
      data: { parent_id: 1, items: [{ dept_id: 2 }] },
    })
    firstRequest.resolve(undefined)

    await Promise.all([canceled, replacement])
    expect(adapter).toHaveBeenCalledTimes(2)
  })

  it('starts collapsed and expands every unknown level without changing sibling order', async () => {
    const data = new Map<number | null, DepartmentUsageRankingItem[]>([
      [
        null,
        [department(1, null, true, 1000), department(9, null, false, 900)],
      ],
      [1, [department(2, 1, true, 700), department(8, 1, false, 100)]],
      [2, [department(3, 2, true)]],
      [3, [department(4, 3, true)]],
      [4, [department(5, 4, true)]],
      [5, [department(6, 5)]],
    ])
    const get = vi
      .spyOn(api, 'get')
      .mockImplementation(async (_url, config) => {
        const parent =
          (config?.params as { parent_id?: number })?.parent_id ?? null
        return {
          data: {
            success: true,
            message: '',
            data: response(parent, data.get(parent) ?? []),
          },
        }
      })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    expect(get).toHaveBeenCalledTimes(1)

    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 2, 3, 4, 5, 6, 8, 9,
    ])
    expect(hook.result.current.rows[5].depth).toBe(5)
    expect(hook.result.current.rows[5].path).toEqual([
      'Department 1',
      'Department 2',
      'Department 3',
      'Department 4',
      'Department 5',
      'Department 6',
    ])
    expect(hook.result.current.rows[0].quota).toBe(1000)
    act(() => hook.result.current.collapseAll())
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([1, 9])
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(get).toHaveBeenCalledTimes(6)
    hook.client.clear()
  })

  it('limits all branch reads to four and collapse stops queued and late results', async () => {
    const roots = Array.from({ length: 7 }, (_, index) =>
      department(index + 1, null, true)
    )
    const pending = new Map<number, ReturnType<typeof deferred<unknown>>>()
    const get = vi
      .spyOn(api, 'get')
      .mockImplementation(async (_url, config) => {
        const parent = (config?.params as { parent_id?: number })?.parent_id
        if (parent === undefined) {
          return { data: { success: true, data: response(null, roots) } }
        }
        const entry = deferred<unknown>()
        pending.set(parent, entry)
        return entry.promise
      })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(7))
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(pending.size).toBe(4))
    expect(get).toHaveBeenCalledTimes(5)
    act(() => hook.result.current.collapseAll())
    await act(async () => {
      for (const [parent, entry] of pending) {
        entry.resolve({
          data: {
            success: true,
            data: response(parent, [department(parent + 10, parent, true)]),
          },
        })
      }
    })
    expect(hook.result.current.rows.every((row) => !row.expanded)).toBe(true)
    expect(hook.result.current.bulkStatus).toBe('stopped')
    expect(get).toHaveBeenCalledTimes(5)
    hook.client.clear()
  })

  it('reports partial expansion and retries failed branches while reusing success', async () => {
    let failures = 1
    const requested: number[] = []
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        return {
          data: {
            success: true,
            data: response(null, [
              department(1, null, true),
              department(2, null, true),
            ]),
          },
        }
      }
      requested.push(parent)
      if (parent === 2 && failures-- > 0) throw new Error('Branch unavailable')
      return {
        data: {
          success: true,
          data: response(parent, [department(parent + 10, parent)]),
        },
      }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('partial'))
    expect(hook.result.current.progress.failed).toBe(1)
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(requested).toEqual([1, 2, 2])
    expect(hook.result.current.rows).toHaveLength(4)
    hook.client.clear()
  })

  it('collapsing a parent clears remembered descendants and an empty branch becomes a leaf', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      const groups = new Map<number | undefined, DepartmentUsageRankingItem[]>([
        [undefined, [department(1, null, true), department(9, null, true, 0)]],
        [1, [department(2, 1, true)]],
        [2, [department(3, 2)]],
        [9, []],
      ])
      return {
        data: {
          success: true,
          data: response(parent ?? null, groups.get(parent) ?? []),
        },
      }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(
      hook.result.current.rows.find((row) => row.dept_id === 9)?.has_children
    ).toBe(false)
    act(() => hook.result.current.toggle(1))
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([1, 9])
    act(() => hook.result.current.toggle(1))
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 2, 9,
    ])
    expect(hook.result.current.rows[1].expanded).toBe(false)
    hook.client.clear()
  })

  it('manual collapse stops bulk work without leaving queued rows waiting forever', async () => {
    const pending = new Map<number, ReturnType<typeof deferred<unknown>>>()
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        return {
          data: {
            success: true,
            data: response(
              null,
              Array.from({ length: 7 }, (_, index) =>
                department(index + 1, null, true)
              )
            ),
          },
        }
      }
      if (parent === 1) {
        return {
          data: { success: true, data: response(1, [department(11, 1)]) },
        }
      }
      const entry = deferred<unknown>()
      pending.set(parent, entry)
      return entry.promise
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(7))
    act(() => hook.result.current.expandAll())
    await waitFor(() =>
      expect(hook.result.current.rows.some((row) => row.dept_id === 11)).toBe(
        true
      )
    )
    act(() => hook.result.current.toggle(1))
    expect(hook.result.current.bulkStatus).toBe('stopped')
    expect(hook.result.current.rows).toHaveLength(7)
    expect(hook.result.current.rows.every((row) => !row.expanded)).toBe(true)
    await act(async () => {
      for (const [parent, entry] of pending) {
        entry.resolve({ data: { success: true, data: response(parent, []) } })
      }
    })
    expect(hook.result.current.rows.every((row) => !row.expanded)).toBe(true)
    hook.client.clear()
  })

  it('range changes ignore an old branch response and reset expansion', async () => {
    const previous = deferred<unknown>()
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const params = config?.params as { parent_id?: number; from: number }
      if (params.parent_id !== undefined) return previous.promise
      const rootId = params.from === 100 ? 1 : 9
      return {
        data: {
          success: true,
          data: response(null, [department(rootId, null, true)], params.from),
        },
      }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
    act(() => hook.result.current.toggle(1))
    hook.rerender({ from: 110, to: 200, enabled: true })
    await waitFor(() => expect(hook.result.current.rows[0]?.dept_id).toBe(9))
    await act(async () => {
      previous.resolve({
        data: { success: true, data: response(1, [department(2, 1)]) },
      })
    })
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([9])
    expect(hook.result.current.rows[0].expanded).toBe(false)
    hook.client.clear()
  })

  it('structure changes clear old branch caches and repeated changes stop automatic recovery', async () => {
    let rootVersion = 'v1'
    let rootsRead = 0
    const branchVersions: string[] = []
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        rootsRead++
        return {
          data: {
            success: true,
            data: response(null, [department(1, null, true)], 100, rootVersion),
          },
        }
      }
      branchVersions.push(rootVersion)
      return {
        data: {
          success: true,
          data: response(parent, [department(2, parent)], 100, rootVersion),
        },
      }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
    rootVersion = 'v2'
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(rootsRead).toBe(2))
    await waitFor(() =>
      expect(hook.result.current.rows[0]?.expanded).toBe(false)
    )
    expect(hook.result.current.notice).toBe(
      'Department structure changed. Expand departments again.'
    )
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(branchVersions).toEqual(['v2', 'v2'])
    act(() => hook.result.current.collapseAll())
    rootVersion = 'v3'
    await act(async () =>
      hook.client.invalidateQueries({
        predicate: (query) => query.queryKey.includes('branch'),
      })
    )
    act(() => hook.result.current.expandAll())
    await waitFor(() =>
      expect(hook.result.current.error?.message).toBe(
        'Department structure keeps changing. Refresh and try again.'
      )
    )
    expect(rootsRead).toBe(2)
    hook.client.clear()
  })

  it('refreshes sibling order without clearing valid expanded paths', async () => {
    let refreshed = false
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      let items = [
        department(1, null, true, 900),
        department(9, null, false, 100),
      ]
      if (refreshed) {
        items = [
          department(9, null, false, 1000),
          department(1, null, true, 900),
        ]
      }
      if (parent !== undefined) items = [department(2, parent, true)]
      if (parent === 2) items = [department(3, 2)]
      return { data: { success: true, data: response(parent ?? null, items) } }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    refreshed = true
    await act(async () => hook.result.current.refresh())
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      9, 1, 2, 3,
    ])
    expect(
      hook.result.current.rows.find((row) => row.dept_id === 2)?.expanded
    ).toBe(true)
    hook.client.clear()
  })

  it('entering detail stops bulk work and returning restores only successful expansion', async () => {
    const pending = deferred<unknown>()
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        return {
          data: {
            success: true,
            data: response(null, [
              department(1, null, true),
              department(9, null, true),
            ]),
          },
        }
      }
      if (parent === 9) return pending.promise
      return { data: { success: true, data: response(1, [department(2, 1)]) } }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    act(() => hook.result.current.expandAll())
    await waitFor(() =>
      expect(hook.result.current.rows.some((row) => row.dept_id === 2)).toBe(
        true
      )
    )
    hook.rerender({ from: 100, to: 200, enabled: false })
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('stopped'))
    await act(async () =>
      pending.resolve({
        data: { success: true, data: response(9, [department(10, 9)]) },
      })
    )
    hook.rerender({ from: 100, to: 200, enabled: true })
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 2, 9,
    ])
    expect(
      hook.result.current.rows.find((row) => row.dept_id === 9)?.expanded
    ).toBe(false)
    hook.client.clear()
  })

  it('rejects failed business responses instead of showing an empty successful ranking', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: false, message: 'Department statistics unavailable' },
    })
    const hook = setup()
    await waitFor(() =>
      expect(hook.result.current.error?.message).toBe(
        'Department statistics unavailable'
      )
    )
    expect(hook.result.current.rows).toEqual([])
    expect(hook.result.current.canExpandAll).toBe(false)
    hook.client.clear()
  })

  it('revalidates stale roots before declaring every department expanded', async () => {
    let version = 'v1'
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent !== undefined) {
        return {
          data: {
            success: true,
            data: response(
              parent,
              [department(parent + 10, parent)],
              100,
              version
            ),
          },
        }
      }
      const roots = [department(1, null, true)]
      if (version === 'v2') roots.push(department(2, null, true))
      return {
        data: { success: true, data: response(null, roots, 100, version) },
      }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
    const rootKey = departmentRankingQueryKey({ from: 100, to: 200 })
    await act(async () => {
      const data = hook.client.getQueryData(rootKey)
      hook.client.setQueryData(rootKey, data, {
        updatedAt: Date.now() - 61_000,
      })
    })
    version = 'v2'
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    expect(hook.result.current.bulkStatus).toBe('stopped')
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 11, 2, 12,
    ])
    hook.client.clear()
  })

  it('keeps visible expanded branches observed after their cache collection deadline', async () => {
    vi.useFakeTimers()
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      const items =
        parent === undefined
          ? [department(1, null, true), department(9, null, true)]
          : [department(parent + 10, parent)]
      return { data: { success: true, data: response(parent ?? null, items) } }
    })
    const hook = setup({ from: 100, to: 200, enabled: true }, 10)
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(hook.result.current.rows).toHaveLength(2)
    act(() => hook.result.current.toggle(1))
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 11, 9,
    ])
    await act(async () => vi.advanceTimersByTimeAsync(50))
    act(() => hook.result.current.toggle(9))
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 11, 9, 19,
    ])
    hook.client.clear()
  })

  it('a branch retry joins the active bulk task and discovers its remaining descendants', async () => {
    const sibling = deferred<unknown>()
    let failed = false
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        return {
          data: {
            success: true,
            data: response(null, [
              department(1, null, true),
              department(2, null, true),
            ]),
          },
        }
      }
      if (parent === 2) return sibling.promise
      if (parent === 1 && !failed) {
        failed = true
        throw new Error('Temporarily unavailable')
      }
      const items =
        parent === 1 ? [department(11, 1, true)] : [department(12, 11)]
      return { data: { success: true, data: response(parent, items) } }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.progress.failed).toBe(1))
    expect(hook.result.current.bulkStatus).toBe('running')
    act(() => hook.result.current.retry(1))
    await waitFor(() =>
      expect(hook.result.current.rows.some((row) => row.dept_id === 12)).toBe(
        true
      )
    )
    expect(hook.result.current.progress.failed).toBe(0)
    expect(hook.result.current.bulkStatus).toBe('running')
    await act(async () =>
      sibling.resolve({
        data: { success: true, data: response(2, [department(22, 2)]) },
      })
    )
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 11, 12, 2, 22,
    ])
    hook.client.clear()
  })

  it('refresh waits for parents and retains old descendants when a parent fails', async () => {
    let refresh = false
    const parents: number[] = []
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        return {
          data: {
            success: true,
            data: response(null, [department(1, null, true)]),
          },
        }
      }
      parents.push(parent)
      if (refresh && parent === 1) throw new Error('Refresh unavailable')
      const items = parent === 1 ? [department(2, 1, true)] : [department(3, 2)]
      return { data: { success: true, data: response(parent, items) } }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    expect(parents).toEqual([1, 2])
    refresh = true
    await act(async () => hook.result.current.refresh())
    expect(parents).toEqual([1, 2, 1])
    expect(hook.result.current.rows.map((row) => row.dept_id)).toEqual([
      1, 2, 3,
    ])
    expect(hook.result.current.rows[0].branchStatus).toBe('error')
    expect(hook.result.current.rows[0].branchError).toBe('Refresh unavailable')
    hook.client.clear()
  })

  it('refreshing an empty parent removes hidden descendant expansion intents', async () => {
    let empty = false
    const parents: number[] = []
    vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
      const parent = (config?.params as { parent_id?: number })?.parent_id
      if (parent === undefined) {
        return {
          data: {
            success: true,
            data: response(null, [department(1, null, true)]),
          },
        }
      }
      parents.push(parent)
      let items = parent === 1 ? [department(2, 1, true)] : [department(3, 2)]
      if (empty && parent === 1) items = []
      return { data: { success: true, data: response(parent, items) } }
    })
    const hook = setup()
    await waitFor(() => expect(hook.result.current.rows).toHaveLength(1))
    act(() => hook.result.current.expandAll())
    await waitFor(() => expect(hook.result.current.bulkStatus).toBe('complete'))
    empty = true
    await act(async () => hook.result.current.refresh())
    expect(parents).toEqual([1, 2, 1])
    expect(hook.result.current.rows).toHaveLength(1)
    expect(hook.result.current.rows[0].has_children).toBe(false)
    expect(hook.result.current.canCollapseAll).toBe(false)
    hook.client.clear()
  })
})
