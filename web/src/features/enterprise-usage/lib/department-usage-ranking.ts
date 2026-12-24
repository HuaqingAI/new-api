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
import {
  CancelledError,
  isCancelledError,
  queryOptions,
  type QueryClient,
} from '@tanstack/react-query'

import {
  getServerErrorSources,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { departmentRankingQueryKey, getDepartmentUsageRanking } from '../api'
import type {
  DepartmentUsageRankingResponse,
  DepartmentUsageRankingRow,
  DepartmentUsageRankingState,
} from '../types'

export type DepartmentUsageRankingScope = {
  tenantId?: number
  from: number
  to: number
  includeCost?: boolean
}

type RankingSnapshot = Pick<
  DepartmentUsageRankingState,
  | 'rows'
  | 'error'
  | 'notice'
  | 'costContext'
  | 'costCoverage'
  | 'costCalculation'
  | 'bulkStatus'
  | 'progress'
  | 'canExpandAll'
  | 'canCollapseAll'
>

type BranchRequest = {
  parentId: number
  version: string
  costContextId?: string
  generation: number
  force: boolean
  navigation: boolean
  promise: Promise<DepartmentUsageRankingResponse>
  resolve: (data: DepartmentUsageRankingResponse) => void
  reject: (error: unknown) => void
}

type ExpansionTask = {
  visited: Set<number>
  pending: Set<number>
  completed: Set<number>
  failed: Set<number>
  addedExpandedIds: Set<number>
}

class RankingStructureChanged extends Error {
  constructor() {
    super('Department structure changed. Expand departments again.')
  }
}
class RankingCostContextExpired extends Error {
  constructor() {
    super('Cost calculation expired. Refresh the usage ranking.')
  }
}

export function departmentRankingOptions(
  scope: DepartmentUsageRankingScope,
  parentId?: number,
  structureVersion?: string,
  costContextId?: string
) {
  return queryOptions({
    queryKey: departmentRankingQueryKey({
      ...scope,
      parentId,
      structureVersion,
      costContextId,
    }),
    queryFn: async ({ signal }) => {
      let response: DepartmentUsageRankingResponse
      try {
        response = requireServerSuccess(
          await getDepartmentUsageRanking({
            ...scope,
            parentId,
            costContextId,
            signal,
          })
        ).data
      } catch (error) {
        if (
          getServerErrorSources(error).some(
            (source) =>
              source.code === 'COST_CONTEXT_EXPIRED' ||
              source.code === 'COST_CONTEXT_STALE' ||
              source.message === 'COST_CONTEXT_EXPIRED' ||
              source.message_key ===
                'Cost calculation expired. Refresh the usage ranking.'
          )
        ) {
          throw new RankingCostContextExpired()
        }
        throw error
      }
      const invalid = () =>
        new Error('Invalid department usage ranking response')
      if (
        !response ||
        response.tenant_id !== (scope.tenantId ?? 0) ||
        response.parent_id !== (parentId ?? null) ||
        response.from !== scope.from ||
        response.to !== scope.to ||
        response.metric_basis !== 'subtree' ||
        response.sort_field !== 'quota' ||
        response.sort_order !== 'desc' ||
        typeof response.structure_version !== 'string' ||
        !response.structure_version ||
        !Array.isArray(response.items)
      ) {
        throw invalid()
      }
      const ids = new Set<number>()
      for (const item of response.items) {
        if (
          !Number.isSafeInteger(item.dept_id) ||
          item.dept_id <= 0 ||
          item.dept_id === parentId ||
          ids.has(item.dept_id) ||
          item.parent_id !== (parentId ?? null) ||
          typeof item.dept_name !== 'string' ||
          typeof item.has_children !== 'boolean'
        ) {
          throw invalid()
        }
        ids.add(item.dept_id)
        if (
          scope.includeCost &&
          (!['calculated', 'estimated', 'partial', 'unavailable'].includes(
            item.cost_status ?? ''
          ) ||
            (item.cost_usd !== null &&
              (typeof item.cost_usd !== 'string' ||
                !/^\d+\.\d{6}$/.test(item.cost_usd))))
        ) {
          throw invalid()
        }
      }
      if (scope.includeCost && response.cost_context) {
        if (
          !response.cost_context.id ||
          response.cost_context.timezone !== 'Asia/Shanghai' ||
          !Number.isFinite(response.cost_context.as_of) ||
          !Number.isFinite(response.cost_context.expires_at)
        ) {
          throw invalid()
        }
        if (costContextId && response.cost_context.id !== costContextId) {
          throw new RankingCostContextExpired()
        }
      }
      if (scope.includeCost && costContextId && !response.cost_context) {
        throw new RankingCostContextExpired()
      }
      if (structureVersion && response.structure_version !== structureVersion) {
        throw new RankingStructureChanged()
      }
      return response
    },
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })
}

/** Coordinates tree navigation; statistics remain in the Query cache. */
export class DepartmentUsageRankingController {
  private readonly listeners = new Set<() => void>()
  private readonly expanded = new Set<number>()
  private readonly stopped = new Set<number>()
  private readonly queued = new Map<number, BranchRequest>()
  private readonly running = new Map<number, BranchRequest>()
  private enabled = true
  private generation = 0
  private exportGeneration = 0
  private rootVersion: string | undefined
  private rootCostContextId: string | undefined
  private bulkStatus: RankingSnapshot['bulkStatus'] = 'idle'
  private task: ExpansionTask | null = null
  private error: Error | null = null
  private notice: string | null = null
  private recoveries = 0
  private snapshot: RankingSnapshot

  constructor(
    private readonly client: QueryClient,
    private readonly scope: DepartmentUsageRankingScope
  ) {
    this.rootVersion = this.rootData()?.structure_version
    this.rootCostContextId = this.rootData()?.cost_context?.id
    this.snapshot = this.buildSnapshot()
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  getSnapshot = () => this.snapshot

  private rootData() {
    return this.client.getQueryData(
      departmentRankingOptions(this.scope).queryKey
    )
  }

  private branchData(parentId: number) {
    if (!this.rootVersion) return undefined
    return this.client.getQueryData(
      departmentRankingOptions(
        this.scope,
        parentId,
        this.rootVersion,
        this.rootCostContextId
      ).queryKey
    )
  }

  acceptRoot = () => {
    const data = this.rootData()
    if (!data) return
    const contextChanged = this.rootCostContextId !== data.cost_context?.id
    if (this.rootVersion && this.rootVersion !== data.structure_version) {
      this.stopRequests()
      this.expanded.clear()
      this.removeBranchQueries()
      this.task = null
      this.bulkStatus = 'stopped'
      this.notice = 'Department structure changed. Expand departments again.'
    }
    if (contextChanged) {
      this.stopRequests()
      this.removeBranchQueries()
    }
    this.rootVersion = data.structure_version
    this.rootCostContextId = data.cost_context?.id
    this.publish()
    if (contextChanged) {
      for (const id of this.expanded) {
        void this.loadBranch(id).catch(() => undefined)
      }
    }
  }

  setEnabled = (enabled: boolean) => {
    this.enabled = enabled
    if (!enabled) {
      this.stopBulk()
      this.stopRequests()
      for (const id of this.expanded) {
        if (!this.branchData(id)) this.expanded.delete(id)
      }
    }
    this.publish()
  }

  dispose = () => {
    this.enabled = false
    this.stopBulk()
    this.stopRequests()
  }

  toggle = (parentId: number) => {
    if (!this.enabled) return
    const row = this.snapshot.rows.find((item) => item.dept_id === parentId)
    if (!row?.has_children) return
    if (this.expanded.has(parentId)) {
      this.exportGeneration++
      if (this.bulkStatus === 'running') {
        this.stopBulk()
        this.stopRequests()
      }
      const ids = this.subtreeIds(parentId)
      for (const id of ids) this.expanded.delete(id)
      this.cancelBranches(ids)
      this.publish()
      return
    }
    this.expanded.add(parentId)
    if (this.task && this.bulkStatus === 'running') {
      this.scheduleExpansion(this.task, parentId)
    } else {
      void this.loadBranch(parentId).catch(() => undefined)
    }
    this.publish()
  }

  retry = (parentId: number) => {
    if (!this.enabled) return
    this.expanded.add(parentId)
    if (this.task && ['running', 'partial'].includes(this.bulkStatus)) {
      this.task.visited.delete(parentId)
      this.task.failed.delete(parentId)
      this.bulkStatus = 'running'
      this.scheduleExpansion(this.task, parentId)
    } else {
      void this.loadBranch(parentId, true).catch(() => undefined)
    }
    this.publish()
  }

  expandAll = () => {
    if (!this.enabled || this.bulkStatus === 'running' || !this.rootVersion) {
      return
    }
    const task: ExpansionTask = {
      visited: new Set(),
      pending: new Set(),
      completed: new Set(),
      failed: new Set(),
      addedExpandedIds: new Set(),
    }
    this.task = task
    this.bulkStatus = 'running'
    this.error = null
    this.notice = null
    void this.expandRoots(task)
    this.publish()
  }

  private async expandRoots(task: ExpansionTask) {
    try {
      // Revalidate stale roots too: otherwise a newly added root can never be
      // discovered by walking only the previously loaded child branches.
      await this.client.fetchQuery(departmentRankingOptions(this.scope))
      if (this.task !== task || this.bulkStatus !== 'running') return
      this.acceptRoot()
      if (this.bulkStatus !== 'running') return
      for (const item of this.rootData()?.items ?? []) {
        if (item.has_children) this.scheduleExpansion(task, item.dept_id)
      }
      if (task.pending.size === 0) this.bulkStatus = 'complete'
    } catch (error) {
      if (this.task !== task || this.bulkStatus !== 'running') return
      this.bulkStatus = 'partial'
      this.error = error instanceof Error ? error : new Error('Request failed')
    }
    this.publish()
  }

  collapseAll = () => {
    this.stopBulk()
    this.stopRequests()
    this.expanded.clear()
    this.publish()
  }

  refresh = async (recoveringContext = false) => {
    this.stopBulk()
    this.stopRequests()
    if (!recoveringContext) this.recoveries = 0
    this.error = null
    this.notice = null
    let generation = this.generation
    try {
      await this.client.fetchQuery({
        ...departmentRankingOptions(this.scope),
        staleTime: 0,
      })
      if (generation !== this.generation || !this.enabled) return
      this.acceptRoot()
      generation = this.generation
      let parents = (this.rootData()?.items ?? [])
        .filter((item) => this.expanded.has(item.dept_id))
        .map((item) => item.dept_id)
      while (parents.length > 0) {
        const results = await Promise.allSettled(
          parents.map((id) => this.loadBranch(id, true))
        )
        if (generation !== this.generation || !this.enabled) return
        parents = []
        for (const result of results) {
          if (result.status !== 'fulfilled') continue
          for (const child of result.value.items) {
            if (child.has_children && this.expanded.has(child.dept_id)) {
              parents.push(child.dept_id)
            }
          }
        }
      }
      const visibleExpandedIds = new Set(
        this.buildSnapshot()
          .rows.filter((row) => row.expanded)
          .map((row) => row.dept_id)
      )
      for (const id of this.expanded) {
        if (!visibleExpandedIds.has(id)) this.expanded.delete(id)
      }
    } catch (error) {
      if (generation === this.generation && !isCancelledError(error)) {
        this.error =
          error instanceof Error ? error : new Error('Request failed')
      }
    }
    this.publish()
  }

  getExportRows = async (): Promise<DepartmentUsageRankingRow[]> => {
    const root = this.rootData()
    if (!this.enabled || !root || !this.rootVersion) {
      throw new CancelledError({ silent: true })
    }
    const generation = this.generation
    const exportGeneration = this.exportGeneration
    const version = this.rootVersion
    const contextID = this.rootCostContextId
    if (this.scope.includeCost && !contextID) {
      throw new Error('Cost calculation expired. Refresh the usage ranking.')
    }
    const expanded = new Set(this.expanded)
    const seen = new Set(root.items.map((item) => item.dept_id))
    const branches = new Map<number, DepartmentUsageRankingResponse>()
    let parents = root.items.filter((item) => item.has_children)
    while (parents.length > 0) {
      this.assertExportSnapshot(root, generation, exportGeneration)
      const results = await Promise.all(
        parents.map((parent) => this.loadBranch(parent.dept_id, false, false))
      )
      this.assertExportSnapshot(root, generation, exportGeneration)
      parents = []
      for (const data of results) {
        if (data.structure_version !== version) {
          throw new Error(
            'Department structure changed. Expand departments again.'
          )
        }
        if (this.scope.includeCost && data.cost_context?.id !== contextID) {
          throw new Error(
            'Cost calculation expired. Refresh the usage ranking.'
          )
        }
        if (data.parent_id === null) {
          throw new Error('Invalid department usage ranking response')
        }
        branches.set(data.parent_id, data)
        for (const item of data.items) {
          if (seen.has(item.dept_id)) {
            throw new Error('Invalid department usage ranking response')
          }
          seen.add(item.dept_id)
          if (item.has_children) parents.push(item)
        }
      }
    }
    const rows: DepartmentUsageRankingRow[] = []
    const pending = root.items
      .map((item) => ({ item, depth: 0, path: [] as string[] }))
      .reverse()
    while (pending.length > 0) {
      const entry = pending.pop()
      if (!entry) break
      const path = [...entry.path, entry.item.dept_name]
      const children = branches.get(entry.item.dept_id)?.items ?? []
      const hasChildren = entry.item.has_children && children.length > 0
      rows.push({
        ...entry.item,
        has_children: hasChildren,
        depth: entry.depth,
        path,
        expanded: hasChildren && expanded.has(entry.item.dept_id),
        branchStatus: hasChildren ? 'success' : 'idle',
      })
      for (let index = children.length - 1; index >= 0; index--) {
        pending.push({ item: children[index], depth: entry.depth + 1, path })
      }
    }
    this.assertExportSnapshot(root, generation, exportGeneration)
    return rows
  }

  private assertExportSnapshot(
    root: DepartmentUsageRankingResponse,
    generation: number,
    exportGeneration: number
  ) {
    if (
      !this.enabled ||
      this.generation !== generation ||
      this.exportGeneration !== exportGeneration ||
      this.rootData() !== root ||
      this.rootVersion !== root.structure_version ||
      this.rootCostContextId !== root.cost_context?.id
    ) {
      throw new CancelledError({ silent: true })
    }
    if (
      root.cost_context &&
      root.cost_context.expires_at * 1000 <= Date.now()
    ) {
      throw new Error('Cost calculation expired. Refresh the usage ranking.')
    }
  }

  private subtreeIds(parentId: number) {
    const ids = new Set<number>()
    const pending = [parentId]
    while (pending.length) {
      const id = pending.pop()
      if (id === undefined) break
      if (ids.has(id)) continue
      ids.add(id)
      for (const child of this.branchData(id)?.items ?? []) {
        pending.push(child.dept_id)
      }
    }
    return ids
  }

  private scheduleExpansion(task: ExpansionTask, parentId: number) {
    if (
      this.task !== task ||
      this.bulkStatus !== 'running' ||
      task.visited.has(parentId)
    ) {
      return
    }
    task.visited.add(parentId)
    task.pending.add(parentId)
    if (!this.expanded.has(parentId)) task.addedExpandedIds.add(parentId)
    this.expanded.add(parentId)
    void this.loadBranch(parentId)
      .then(
        (data) => {
          if (this.task !== task || this.bulkStatus !== 'running') return
          task.completed.add(parentId)
          for (const child of data.items) {
            if (child.has_children) this.scheduleExpansion(task, child.dept_id)
          }
        },
        (error: unknown) => {
          if (
            this.task === task &&
            this.bulkStatus === 'running' &&
            !isCancelledError(error)
          ) {
            task.failed.add(parentId)
          }
        }
      )
      .finally(() => {
        task.pending.delete(parentId)
        if (this.task !== task || this.bulkStatus !== 'running') return
        if (task.pending.size === 0) {
          this.bulkStatus = task.failed.size > 0 ? 'partial' : 'complete'
        }
        this.publish()
      })
    this.publish()
  }

  private stopBulk() {
    if (this.bulkStatus !== 'running' || !this.task) return
    this.bulkStatus = 'stopped'
    for (const id of this.task.addedExpandedIds) {
      if (!this.branchData(id)) this.expanded.delete(id)
    }
    this.task.pending.clear()
  }

  private loadBranch(parentId: number, force = false, navigation = true) {
    if (!this.enabled || !this.rootVersion) {
      return Promise.reject(new CancelledError({ silent: true }))
    }
    const existing = this.queued.get(parentId) ?? this.running.get(parentId)
    if (existing) {
      existing.navigation ||= navigation
      return existing.promise
    }
    const options = departmentRankingOptions(
      this.scope,
      parentId,
      this.rootVersion,
      this.rootCostContextId
    )
    const state = this.client.getQueryState(options.queryKey)
    if (
      !force &&
      state?.data &&
      state.status === 'success' &&
      !state.isInvalidated &&
      Date.now() - state.dataUpdatedAt < 60_000
    ) {
      return Promise.resolve(state.data)
    }
    let resolve!: BranchRequest['resolve']
    let reject!: BranchRequest['reject']
    const promise = new Promise<DepartmentUsageRankingResponse>(
      (accept, decline) => {
        resolve = accept
        reject = decline
      }
    )
    const request: BranchRequest = {
      parentId,
      version: this.rootVersion,
      costContextId: this.rootCostContextId,
      generation: this.generation,
      force,
      navigation,
      promise,
      resolve,
      reject,
    }
    this.stopped.delete(parentId)
    this.queued.set(parentId, request)
    this.pump()
    return promise
  }

  private pump() {
    while (this.enabled && this.running.size < 4 && this.queued.size > 0) {
      const request = this.queued.values().next().value
      if (!request) break
      this.queued.delete(request.parentId)
      this.running.set(request.parentId, request)
      void this.runRequest(request)
    }
    this.publish()
  }

  private async runRequest(request: BranchRequest) {
    try {
      const data = await this.client.fetchQuery({
        ...departmentRankingOptions(
          this.scope,
          request.parentId,
          request.version,
          request.costContextId
        ),
        staleTime: request.force ? 0 : 60_000,
      })
      if (request.generation !== this.generation) return
      if (request.navigation && data.items.length === 0) {
        this.expanded.delete(request.parentId)
      }
      request.resolve(data)
    } catch (error) {
      request.reject(error)
      if (
        error instanceof RankingCostContextExpired &&
        request.navigation &&
        request.generation === this.generation
      ) {
        if (this.recoveries++ === 0) void this.refresh(true)
        else {
          this.error = new Error(
            'Cost calculation expired. Refresh the usage ranking.'
          )
          this.publish()
        }
      }
      if (
        error instanceof RankingStructureChanged &&
        request.navigation &&
        request.generation === this.generation
      ) {
        void this.recoverStructure()
      }
    } finally {
      if (this.running.get(request.parentId) === request) {
        this.running.delete(request.parentId)
      }
      this.pump()
    }
  }

  private stopRequests() {
    this.generation++
    this.cancelBranches(
      new Set([...this.queued.keys(), ...this.running.keys()])
    )
  }

  private cancelBranches(ids: Set<number>) {
    for (const request of [...this.queued.values(), ...this.running.values()]) {
      if (!ids.has(request.parentId)) continue
      this.stopped.add(request.parentId)
      request.reject(new CancelledError({ silent: true }))
      void this.client.cancelQueries({
        queryKey: departmentRankingOptions(
          this.scope,
          request.parentId,
          request.version,
          request.costContextId
        ).queryKey,
        exact: true,
      })
      this.queued.delete(request.parentId)
      this.running.delete(request.parentId)
    }
  }

  private removeBranchQueries() {
    const scopeKey = departmentRankingQueryKey(this.scope).slice(0, -1)
    this.client.removeQueries({ queryKey: [...scopeKey, 'branch'] })
  }

  private async recoverStructure() {
    this.stopBulk()
    this.stopRequests()
    this.expanded.clear()
    this.task = null
    this.removeBranchQueries()
    if (this.recoveries++ > 0) {
      this.error = new Error(
        'Department structure keeps changing. Refresh and try again.'
      )
      this.publish()
      return
    }
    this.notice = 'Department structure changed. Expand departments again.'
    this.publish()
    try {
      await this.client.fetchQuery({
        ...departmentRankingOptions(this.scope),
        staleTime: 0,
      })
      this.acceptRoot()
    } catch (error) {
      if (!isCancelledError(error)) {
        this.error =
          error instanceof Error ? error : new Error('Request failed')
        this.publish()
      }
    }
  }

  private buildSnapshot(): RankingSnapshot {
    const rows: DepartmentUsageRankingRow[] = []
    const seen = new Set<number>()
    const pending = (this.rootData()?.items ?? [])
      .map((item) => ({ item, depth: 0, path: [] as string[] }))
      .reverse()
    while (pending.length > 0) {
      const entry = pending.pop()
      if (!entry) break
      if (seen.has(entry.item.dept_id)) continue
      seen.add(entry.item.dept_id)
      const id = entry.item.dept_id
      const data = this.branchData(id)
      const hasChildren = entry.item.has_children && data?.items.length !== 0
      const expanded = hasChildren && this.expanded.has(id)
      const path = [...entry.path, entry.item.dept_name]
      const row: DepartmentUsageRankingRow = {
        ...entry.item,
        has_children: hasChildren,
        depth: entry.depth,
        path,
        expanded,
        branchStatus: 'idle',
      }
      if (expanded && this.rootVersion) {
        const state = this.client.getQueryState(
          departmentRankingOptions(
            this.scope,
            id,
            this.rootVersion,
            this.rootCostContextId
          ).queryKey
        )
        if (this.queued.has(id)) row.branchStatus = 'queued'
        else if (this.running.has(id)) row.branchStatus = 'loading'
        else if (state?.status === 'error') {
          row.branchStatus = 'error'
          row.branchError = state.error?.message ?? 'Request failed'
        } else if (data) row.branchStatus = 'success'
        else if (this.stopped.has(id)) row.branchStatus = 'stopped'
        if (data) {
          for (let index = data.items.length - 1; index >= 0; index--) {
            pending.push({
              item: data.items[index],
              depth: entry.depth + 1,
              path,
            })
          }
        }
      }
      rows.push(row)
    }
    return {
      rows,
      error: this.error,
      costContext: this.rootData()?.cost_context,
      costCoverage: this.rootData()?.cost_coverage,
      costCalculation: this.rootData()?.cost_calculation,
      notice: this.notice,
      bulkStatus: this.bulkStatus,
      progress: {
        completed: this.task?.completed.size ?? 0,
        running: this.bulkStatus === 'running' ? this.running.size : 0,
        failed: this.task?.failed.size ?? 0,
      },
      canExpandAll:
        this.enabled &&
        this.bulkStatus !== 'running' &&
        rows.some((item) => item.has_children),
      canCollapseAll: this.bulkStatus === 'running' || this.expanded.size > 0,
    }
  }

  private publish() {
    this.snapshot = this.buildSnapshot()
    for (const listener of this.listeners) listener()
  }
}
