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

import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessageKey,
  getServerErrorSources,
  safeServerErrorMessage,
} from '@/lib/server-error-message'

import type { EnterpriseBudgetErrorData } from '../types'

export function createRenameUsernameSchema(t: (key: string) => string) {
  return z.object({
    tenant_id: z.coerce.number().int().nonnegative(),
    new_username: z
      .string()
      .trim()
      .min(3, t('Username must be 3-20 characters'))
      .max(20, t('Username must be 3-20 characters'))
      .regex(
        /^[a-z0-9]+(?:_[a-z0-9]+)*$/,
        t(
          'Username can only use lowercase letters, numbers, and single underscores'
        )
      ),
  })
}

export function createBudgetSchema(t: (key: string) => string) {
  return z
    .object({
      tenant_id: z.coerce.number().int().nonnegative(),
      department_id: z.coerce.number().int().positive(),
      type: z.enum(['balance', 'subscription']),
      total_quota: z.coerce.number().int().nonnegative(),
      cycle_quota: z.coerce.number().int().nonnegative(),
      cycle_type: z.enum(['daily', 'weekly', 'monthly', 'custom']),
      cycle_started_at: z.string().trim(),
      custom_seconds: z.coerce.number().int().nonnegative(),
      expires_at: z.string().trim(),
    })
    .superRefine((value, ctx) => {
      if (value.type === 'balance' && value.total_quota <= 0) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['total_quota'],
          message: t('Balance budget quota must be greater than 0'),
        })
      }
      if (value.type === 'subscription') {
        if (value.cycle_quota <= 0) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['cycle_quota'],
            message: t(
              'Subscription budget cycle quota must be greater than 0'
            ),
          })
        }
        if (!value.cycle_started_at) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['cycle_started_at'],
            message: t('Subscription budget cycle start time is required'),
          })
        }
        if (value.cycle_type === 'custom' && value.custom_seconds <= 0) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['custom_seconds'],
            message: t('Custom cycle must be greater than 0 seconds'),
          })
        }
      }
    })
}

export function createAllocationSchema(t: (key: string) => string) {
  return z.object({
    tenant_id: z.coerce.number().int().nonnegative(),
    department_id: z.coerce.number().int().positive(),
    department_budget_id: z.coerce.number().int().positive(),
    target_user_id: z.coerce.number().int().positive(),
    committed_quota: z.coerce
      .number()
      .int()
      .positive({
        message: t('Allocation quota must be greater than 0'),
      }),
    reason: z.string().trim().max(500).default(''),
  })
}

export function createDelegationSchema(t: (key: string) => string) {
  return z.object({
    tenant_id: z.coerce.number().int().nonnegative(),
    source_department_id: z.coerce.number().int().positive(),
    source_budget_id: z.coerce.number().int().positive(),
    target_department_id: z.coerce.number().int().positive(),
    target_budget_id: z.coerce.number().int().positive(),
    committed_quota: z.coerce
      .number()
      .int()
      .positive({
        message: t('Delegation quota must be greater than 0'),
      }),
    reason: z.string().trim().max(500).default(''),
  })
}

export function createQuotaRequestSchema(t: (key: string) => string) {
  return z
    .object({
      tenant_id: z.coerce.number().int().nonnegative(),
      department_id: z.coerce.number().int().positive(),
      department_budget_id: z.coerce
        .number()
        .int()
        .positive({
          message: t('Choose a target budget pool'),
        }),
      budget_mode: z.enum(['department_budget', 'public_budget']),
      requested_amount_usd: z
        .string()
        .trim()
        .regex(
          /^(?:0|[1-9]\d*)(?:\.\d{1,2})?$/,
          t('Enter a positive USD amount with at most two decimal places')
        )
        .refine(
          (value) => Number(value) > 0 && Number.isFinite(Number(value)),
          t('Enter a positive USD amount with at most two decimal places')
        ),
      request_reason: z
        .string()
        .trim()
        .min(1, t('Request reason is required'))
        .max(300, t('Request reason must not exceed 300 characters')),
      hose_mode: z.enum(['', 'create', 'existing']),
      hose_flow_id: z.string().default(''),
    })
    .superRefine((values, context) => {
      if (!values.hose_mode) {
        context.addIssue({
          code: 'custom',
          path: ['hose_mode'],
          message: t('Choose whether you have already applied in Hose'),
        })
      }
      if (values.hose_mode === 'existing' && !values.hose_flow_id) {
        context.addIssue({
          code: 'custom',
          path: ['hose_flow_id'],
          message: t('Choose a Hose application'),
        })
      }
    })
}

export type QuotaRequestFormValues = z.infer<
  ReturnType<typeof createQuotaRequestSchema>
>

export function createBudgetResizeSchema(t: (key: string) => string) {
  return z.object({
    quota: z.coerce
      .number()
      .int()
      .positive({
        message: t('Budget pool capacity must be greater than 0'),
      }),
  })
}

export function createQuotaRequestDecisionSchema(t: (key: string) => string) {
  return z
    .object({
      action: z.enum(['approve', 'reject']),
      approved_quota: z.coerce.number().int().nonnegative(),
      approval_reason: z.string().trim().max(500).default(''),
      rejected_reason: z.string().trim().max(500).default(''),
    })
    .superRefine((value, ctx) => {
      if (value.action === 'approve') {
        if (value.approved_quota <= 0) {
          ctx.addIssue({
            code: z.ZodIssueCode.custom,
            path: ['approved_quota'],
            message: t('Approved quota must be greater than 0'),
          })
        }
      }
      if (value.action === 'reject' && !value.rejected_reason) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['rejected_reason'],
          message: t('Rejected requests must include a reject reason'),
        })
      }
    })
}

export function renderEnterpriseApiMessage(
  result: unknown,
  translator: (key: string, options?: Record<string, unknown>) => string
) {
  if (!result || typeof result !== 'object') return translator('Request failed')
  const payload = result as Record<string, unknown>
  if (typeof payload.message_key === 'string' && payload.message_key) {
    const params = payload.message_params
    return translator(
      payload.message_key,
      params && typeof params === 'object' && !Array.isArray(params)
        ? (params as Record<string, unknown>)
        : undefined
    )
  }
  const maybeReason =
    payload.data && typeof payload.data === 'object' && 'reason' in payload.data
      ? (payload.data as EnterpriseBudgetErrorData).reason
      : undefined
  if (typeof maybeReason === 'string' && maybeReason) {
    return translator(maybeReason)
  }
  if (typeof payload.message === 'string' && payload.message) {
    return translator(payload.message)
  }
  return translator('Request failed')
}

export const __testRenderApiMessage = renderEnterpriseApiMessage

export function handleEnterpriseApiError(
  error: unknown,
  translator: (key: string, options?: Record<string, unknown>) => string
) {
  const sources = getServerErrorSources(error)
  const protectedMessage = sources.some(
    (source) => source[safeServerErrorMessage]
  )
  const response = sources.find((source) => source.success === false)
  if (response && !protectedMessage && !getServerErrorMessageKey(error)) {
    handleServerError(error, undefined, {
      title: renderEnterpriseApiMessage(response, translator),
    })
    return
  }
  handleServerError(error)
}

export function __testRenderUsernameMutationMessage(
  result: { message?: string } | null | undefined,
  translator: (key: string) => string
) {
  if (!result?.message) return translator('Request failed')
  return translator(result.message)
}
