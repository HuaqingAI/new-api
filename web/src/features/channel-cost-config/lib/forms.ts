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

import dayjs from '@/lib/dayjs'

const date = z
  .string()
  .regex(/^\d{4}-\d{2}-\d{2}$/, 'Please select a date')
  .refine(
    (value) => dayjs(value).format('YYYY-MM-DD') === value,
    'Please select a date'
  )
const money = z
  .string()
  .regex(
    /^\d+(?:\.\d{1,6})?$/,
    'Enter a valid USD amount with up to 6 decimal places'
  )
  .refine(
    (value) => Number(value) <= 1_000_000,
    'Amount must not exceed USD 1,000,000'
  )

export const resourcePolicyFormSchema = z.object({
  monthly_amount_usd: money,
  anchor_date: date,
  auto_renew_planned: z.boolean(),
})
export const resourceCreateFormSchema = resourcePolicyFormSchema.extend({
  name: z.string().trim().min(1, 'Name is required').max(255),
  provider_code: z.string().trim().min(1, 'Provider is required').max(64),
  identity_kind: z.enum(['managed', 'provider']),
  identity_key: z
    .string()
    .trim()
    .min(1, 'Resource identity is required')
    .max(128),
})
export const bindingFormSchema = z
  .object({
    cost_mode: z.enum(['metered', 'subscription']),
    subscription_resource_id: z.string(),
    effective_from_date: date,
  })
  .superRefine((value, ctx) => {
    if (
      value.cost_mode === 'subscription' &&
      !/^\d+$/.test(value.subscription_resource_id)
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['subscription_resource_id'],
        message: 'Select a paid resource',
      })
    }
  })
export const periodFormSchema = z
  .object({
    period_start_date: date,
    period_end_date: date,
    amount_usd: money,
    payment_status: z.enum(['planned', 'confirmed', 'void']),
    note: z.string().trim().max(512),
  })
  .superRefine((value, ctx) => {
    const days = dayjs(value.period_end_date).diff(
      dayjs(value.period_start_date),
      'day'
    )
    if (days < 1 || days > 366) {
      ctx.addIssue({
        code: 'custom',
        path: ['period_end_date'],
        message: 'The period must cover 1 to 366 days',
      })
    }
  })
export type BindingFormValues = z.infer<typeof bindingFormSchema>
export type ResourcePolicyFormValues = z.infer<typeof resourcePolicyFormSchema>
export type ResourceCreateFormValues = z.infer<typeof resourceCreateFormSchema>
export type PeriodFormValues = z.infer<typeof periodFormSchema>

export const channelsReturnSearchSchema = z.object({
  page: z.number().optional(),
  pageSize: z.number().optional(),
  filter: z.string().optional(),
  status: z.array(z.string()).optional(),
  type: z.array(z.string()).optional(),
  group: z.array(z.string()).optional(),
  model: z.string().optional(),
})
export const channelCostSearchSchema = z.object({
  return_search: channelsReturnSearchSchema.optional().catch(undefined),
})

export function todayInShanghai() {
  return dayjs().tz('Asia/Shanghai').format('YYYY-MM-DD')
}
