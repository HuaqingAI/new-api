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
import { z } from 'zod'

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

const money = z.string().regex(/^\d+(?:\.\d{1,6})?$/)
const date = z.string().regex(/^\d{4}-\d{2}-\d{2}$/)
const policySchema = z.object({
  id: z.number(),
  channel_id: z.number(),
  cost_mode: z.enum(['metered', 'subscription']),
  subscription_resource_id: z.number().nullable(),
  effective_from_date: date,
  effective_to_date: date.nullable(),
  record_status: z.enum(['active', 'superseded']),
})
const bindingSchema = z.object({
  channel_id: z.number(),
  channel_name: z.string(),
  revision: z.string().regex(/^\d+$/),
  cost_mode: z.enum(['metered', 'subscription']),
  subscription_resource_id: z.number().nullable(),
  policy_source: z.enum(['default', 'explicit']),
  can_manage: z.boolean(),
  history: z.array(policySchema),
})
const resourceSchema = z.object({
  id: z.number(),
  name: z.string(),
  provider_code: z.string(),
  identity_kind: z.enum(['provider', 'managed']),
  identity_key: z.string(),
  status: z.enum(['active', 'archived']),
  revision: z.string().regex(/^\d+$/),
  monthly_amount_usd: money,
  recurrence_kind: z.enum(['manual', 'calendar_month', 'fixed_days']),
  anchor_date: z.string(),
  recurrence_days: z.number(),
  auto_renew_planned: z.boolean(),
  created_at: z.number(),
  updated_at: z.number(),
})
const periodSchema = z.object({
  id: z.number(),
  resource_id: z.number(),
  period_start_date: date,
  period_end_date: date,
  amount_usd: money,
  payment_status: z.enum(['planned', 'confirmed', 'void']),
  record_status: z.enum(['active', 'superseded']),
  supersedes_id: z.number().nullable(),
  note: z.string(),
  created_at: z.number(),
})
const resourcesSchema = z.object({
  items: z.array(resourceSchema),
  total: z.number(),
  page: z.number(),
  page_size: z.number(),
})
const periodsSchema = z.object({
  items: z.array(periodSchema),
  total: z.number(),
  page: z.number(),
  page_size: z.number(),
  resource_revision: z.string().regex(/^\d+$/),
})
export type CostBinding = z.infer<typeof bindingSchema>
export type CostPolicy = z.infer<typeof policySchema>
export type CostResource = z.infer<typeof resourceSchema>
export type CostPeriod = z.infer<typeof periodSchema>
export type ResourcePolicyInput = Pick<
  CostResource,
  | 'monthly_amount_usd'
  | 'recurrence_kind'
  | 'anchor_date'
  | 'recurrence_days'
  | 'auto_renew_planned'
>
export type PeriodInput = Pick<
  CostPeriod,
  | 'period_start_date'
  | 'period_end_date'
  | 'amount_usd'
  | 'payment_status'
  | 'note'
> & { expected_resource_revision: string; idempotency_key?: string }

export const costQueryKeys = {
  all: ['channel-cost'] as const,
  binding: (id: number) => ['channel-cost', 'binding', id] as const,
  resources: (page: number) => ['channel-cost', 'resources', page] as const,
  resource: (id: number) => ['channel-cost', 'resource', id] as const,
  periods: (id: number, page: number) =>
    ['channel-cost', 'periods', id, page] as const,
}

export async function getCostBinding(id: number) {
  const response = await api.get(`/api/channel/${id}/cost-policy`)
  return bindingSchema.parse(requireServerSuccess(response.data).data)
}

export async function saveCostBinding(
  id: number,
  input: {
    expected_channel_revision: string
    expected_resource_revision?: string
    cost_mode: 'metered' | 'subscription'
    subscription_resource_id: number | null
    effective_from_date: string
  }
) {
  const response = await api.put(`/api/channel/${id}/cost-policy`, input)
  return bindingSchema.parse(requireServerSuccess(response.data).data)
}

export async function listCostResources(page = 1) {
  const response = await api.get('/api/channel-cost-resources', {
    params: { page, page_size: 50 },
  })
  return resourcesSchema.parse(requireServerSuccess(response.data).data)
}

export async function getCostResource(id: number) {
  const response = await api.get(`/api/channel-cost-resources/${id}`)
  return z
    .object({ resource: resourceSchema, bindings: z.array(policySchema) })
    .parse(requireServerSuccess(response.data).data)
}

export async function createCostResource(
  input: Pick<
    CostResource,
    'name' | 'provider_code' | 'identity_kind' | 'identity_key'
  > & {
    initial_policy: ResourcePolicyInput
  }
) {
  const response = await api.post('/api/channel-cost-resources', input)
  return resourceSchema.parse(requireServerSuccess(response.data).data)
}

export async function updateCostResource(
  id: number,
  input: {
    expected_resource_revision: string
    name: string
    status: CostResource['status']
  }
) {
  const response = await api.put(`/api/channel-cost-resources/${id}`, input)
  return resourceSchema.parse(requireServerSuccess(response.data).data)
}

export async function saveResourcePolicy(
  id: number,
  input: ResourcePolicyInput & { expected_resource_revision: string }
) {
  const response = await api.put(
    `/api/channel-cost-resources/${id}/policy`,
    input
  )
  return resourceSchema.parse(requireServerSuccess(response.data).data)
}

export async function listResourcePeriods(id: number, page = 1) {
  const response = await api.get(`/api/channel-cost-resources/${id}/periods`, {
    params: { page, page_size: 50 },
  })
  return periodsSchema.parse(requireServerSuccess(response.data).data)
}

export async function saveResourcePeriod(
  id: number,
  input: PeriodInput,
  periodId?: number
) {
  const url = `/api/channel-cost-resources/${id}/periods`
  const response =
    periodId === undefined
      ? await api.post(url, input)
      : await api.put(`${url}/${periodId}`, input)
  return z
    .object({
      period: periodSchema,
      resource_revision: z.string().regex(/^\d+$/),
    })
    .parse(requireServerSuccess(response.data).data)
}
