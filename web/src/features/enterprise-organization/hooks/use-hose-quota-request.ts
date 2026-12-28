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
import { useQueryClient, type QueryFilters } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import type { UseFormReturn } from 'react-hook-form'

import {
  getServerErrorSources,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { submitQuotaRequest } from '../api'
import type { QuotaRequestFormValues } from '../lib/form-schemas'
import type { HoseFlowItem } from '../types'

export function useHoseQuotaRequest(
  form: UseFormReturn<QuotaRequestFormValues>,
  userId: number | null
) {
  const queryClient = useQueryClient()
  const tenantId = form.watch('tenant_id') || 0
  const departmentId = form.watch('department_id')
  const budgetId = form.watch('department_budget_id')
  const sessionId = useAuthStore((state) => state.auth.session?.sid ?? '')
  const scope = `${userId}:${sessionId}:${tenantId}:${departmentId}:${budgetId}`
  const [selection, setSelection] = useState<{
    scope: string
    item: HoseFlowItem
  } | null>(null)
  const [manualCheck, setManualCheck] = useState<{
    scope: string
    code?: string
  } | null>(null)
  const intent = useRef<{ fingerprint: string; key: string } | null>(null)
  const inFlight = useRef<ReturnType<typeof submitQuotaRequest> | null>(null)
  const hasRequestScope = Boolean(userId && departmentId && budgetId)
  const selectedFlow = selection?.scope === scope ? selection.item : null
  const requiresManualCheck = manualCheck?.scope === scope

  const reset = () => {
    intent.current = null
    setSelection(null)
    setManualCheck(null)
    form.setValue('hose_mode', '')
    form.setValue('hose_flow_id', '')
    form.setValue('requested_amount_usd', '')
    form.setValue('request_reason', '')
  }

  const submit = async (values: QuotaRequestFormValues) => {
    if (inFlight.current) return inFlight.current
    if (!hasRequestScope || requiresManualCheck) {
      throw new Error('Hose application is unavailable')
    }
    if (
      values.hose_mode === 'existing' &&
      (!selectedFlow || selectedFlow.flow_id !== values.hose_flow_id)
    ) {
      throw new Error('Choose a Hose application')
    }
    if (values.hose_mode !== 'create' && values.hose_mode !== 'existing') {
      throw new Error('Choose whether you have already applied in Hose')
    }
    const payload = {
      tenant_id: values.tenant_id,
      department_id: values.department_id,
      department_budget_id: values.department_budget_id,
      budget_mode: values.budget_mode,
      requested_amount_usd: values.requested_amount_usd.trim(),
      request_reason: values.request_reason.trim(),
      hose: {
        mode: values.hose_mode,
        ...(values.hose_mode === 'existing'
          ? { flow_id: values.hose_flow_id }
          : {}),
      },
    }
    const fingerprint = JSON.stringify([scope, payload])
    if (intent.current?.fingerprint !== fingerprint) {
      intent.current = { fingerprint, key: crypto.randomUUID() }
    }
    const requestKey = intent.current.key
    const pendingRequest = (async () => {
      try {
        const result = requireServerSuccess(
          await submitQuotaRequest({
            ...payload,
            idempotency_key: requestKey,
          })
        )
        if (!result.data?.item || !result.data.hose_link) {
          setManualCheck({ scope })
          throw new Error(
            'Submission result could not be confirmed. Check Hose before submitting again.'
          )
        }
        const flowQueries: QueryFilters = {
          queryKey: ['enterprise', 'hose-quota-request', 'flows'],
          predicate: (query) =>
            typeof query.queryKey[3] === 'string' &&
            query.queryKey[3].startsWith(`${userId}:`),
        }
        await queryClient.cancelQueries(flowQueries)
        await queryClient.invalidateQueries({
          ...flowQueries,
          refetchType: 'none',
        })
        return result
      } catch (error) {
        let knownFailure = false
        for (const source of getServerErrorSources(error)) {
          if (!source || typeof source !== 'object') continue
          const data = source as Record<string, unknown>
          if (data.success === false) knownFailure = true
          if (
            data.require_manual_check === true ||
            data.hose_flow_id ||
            data.hose_code
          ) {
            setManualCheck({
              scope,
              code:
                typeof data.hose_code === 'string' ? data.hose_code : undefined,
            })
          }
        }
        if (!knownFailure) setManualCheck({ scope })
        throw error
      } finally {
        inFlight.current = null
      }
    })()
    inFlight.current = pendingRequest
    return pendingRequest
  }

  return {
    hasRequestScope,
    scope,
    tenantId,
    userId,
    selectedFlow,
    canSubmit: hasRequestScope && !requiresManualCheck,
    requiresManualCheck,
    manualCheckCode: requiresManualCheck ? manualCheck.code : undefined,
    setSelectedFlow: (item: HoseFlowItem | null) => {
      setSelection(item ? { scope, item } : null)
      if (item) {
        setManualCheck(null)
        intent.current = null
      }
    },
    reset,
    submit,
  }
}

export type HoseQuotaRequestWorkflow = ReturnType<typeof useHoseQuotaRequest>
