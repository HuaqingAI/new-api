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
/* oxlint-disable react/only-export-components */
import { zodResolver } from '@hookform/resolvers/zod'
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query'
import { Coins } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useForm, type Resolver } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import {
  getQuotaRequestCapability,
  getUserDepartments,
  quotaRequestQueryScopeKey,
  submitQuotaRequest,
  userDepartmentsQueryKey,
  governanceNotificationQueryKey,
  governanceTimelineQueryKey,
} from '@/features/enterprise-organization/api'
import { handleEnterpriseApiError } from '@/features/enterprise-organization/lib/form-schemas'
import { QuotaAmountInput } from '@/features/enterprise-organization/quota-amount-controls'
import { getQuotaRequestBudgetTriggerLabel } from '@/features/enterprise-organization/quota-request-budget-display'
import {
  QuotaRequestBudgetOption,
  QuotaRequestBudgetSummary,
} from '@/features/enterprise-organization/quota-request-budget-display-components'
import type { UserDepartmentItem } from '@/features/enterprise-organization/types'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { UserWalletData } from '../types'

const activeMembershipStatus = 1

function createWalletQuotaRequestSchema(t: (key: string) => string) {
  return z.object({
    tenant_id: z.coerce.number().int().nonnegative(),
    department_id: z.coerce
      .number()
      .int()
      .positive({
        message: t('Choose a target department'),
      }),
    department_budget_id: z.coerce
      .number()
      .int()
      .positive({
        message: t('Choose a target budget pool'),
      }),
    budget_mode: z.enum(['department_budget', 'public_budget']),
    requested_quota: z.coerce
      .number()
      .int()
      .positive({
        message: t('Requested quota must be greater than 0'),
      }),
    request_reason: z.string().trim().max(500).default(''),
  })
}

export function getEmployeeQuotaRequestDepartmentOptions(
  items: UserDepartmentItem[]
) {
  return items.filter((item) => item.status === activeMembershipStatus)
}

function getEmployeeQuotaRequestDepartmentLabel(
  item: Pick<UserDepartmentItem, 'department_id' | 'department_name'>
) {
  return item.department_name || `#${item.department_id}`
}

export function resolveEmployeeQuotaRequestBudgetId(
  availableBudgetIds: number[],
  selectedBudgetId: number | null | undefined
) {
  if (
    selectedBudgetId != null &&
    availableBudgetIds.includes(selectedBudgetId)
  ) {
    return selectedBudgetId
  }
  return null
}

export function EmployeeQuotaRequestCard({
  user,
}: {
  user: UserWalletData | null
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const schema = createWalletQuotaRequestSchema(t)
  type QuotaRequestFormValues = z.infer<typeof schema>
  const [selectedDepartmentId, setSelectedDepartmentId] = useState<
    number | null
  >(null)
  const form = useForm<QuotaRequestFormValues>({
    resolver: zodResolver(
      schema
    ) as unknown as Resolver<QuotaRequestFormValues>,
    defaultValues: {
      tenant_id: 0,
      department_id: 0,
      department_budget_id: 0,
      budget_mode: 'department_budget',
      requested_quota: 0,
      request_reason: '',
    },
  })
  const tenantId = form.watch('tenant_id')
  const selectedBudgetId = form.watch('department_budget_id')
  const normalizedTenantId = tenantId || 0

  const departmentsQuery = useQuery({
    queryKey: userDepartmentsQueryKey(user?.id ?? null),
    queryFn: async () => {
      if (!user?.id) return []
      const result = await getUserDepartments(user.id)
      if (!result.success) {
        throw new Error(result.message || t('Request failed'))
      }
      return getEmployeeQuotaRequestDepartmentOptions(result.data?.items ?? [])
    },
    enabled: Boolean(user?.id),
  })
  const departments = useMemo(
    () => departmentsQuery.data ?? [],
    [departmentsQuery.data]
  )
  const currentDepartment = useMemo(
    () =>
      departments.find((item) => item.department_id === selectedDepartmentId) ??
      null,
    [departments, selectedDepartmentId]
  )

  useEffect(() => {
    if (!selectedDepartmentId && departments.length > 0) {
      const first = departments[0]
      setSelectedDepartmentId(first.department_id)
      form.setValue('department_id', first.department_id)
      form.setValue('tenant_id', first.tenant_id ?? 0)
    }
  }, [departments, form, selectedDepartmentId])

  const capabilityQuery = useQuery({
    queryKey: [
      ...quotaRequestQueryScopeKey(
        selectedDepartmentId ?? 0,
        normalizedTenantId
      ),
      'capability',
      'wallet-entry',
    ],
    queryFn: async () => {
      if (!selectedDepartmentId) {
        return { can_submit: false, can_govern: false, budgets: [] }
      }
      const result = await getQuotaRequestCapability(
        selectedDepartmentId,
        tenantId || undefined
      )
      if (!result.success) {
        throw new Error(result.message || t('Request failed'))
      }
      return (
        result.data ?? { can_submit: false, can_govern: false, budgets: [] }
      )
    },
    enabled: Boolean(selectedDepartmentId),
  })
  const budgets = useMemo(
    () =>
      (capabilityQuery.data?.budgets ?? []).map((item) => {
        if (item.type !== 'subscription') return item
        const remaining =
          item.allocated_total < 0
            ? 0
            : Math.max(0, item.cycle_quota - item.allocated_total)
        return { ...item, remaining }
      }),
    [capabilityQuery.data?.budgets]
  )
  const availableBudgetIds = useMemo(
    () =>
      budgets
        .filter(
          (item) =>
            item.status === 'active' &&
            (!item.parent_status || item.parent_status === 'active')
        )
        .map((item) => item.id),
    [budgets]
  )
  const selectedBudget = useMemo(
    () => budgets.find((item) => item.id === selectedBudgetId) ?? null,
    [budgets, selectedBudgetId]
  )

  useEffect(() => {
    const resolvedBudgetId = resolveEmployeeQuotaRequestBudgetId(
      availableBudgetIds,
      selectedBudgetId
    )
    if (selectedBudgetId && !resolvedBudgetId) {
      form.setValue('department_budget_id', 0)
      form.clearErrors('requested_quota')
    }
  }, [availableBudgetIds, form, selectedBudgetId])

  useEffect(() => {
    if (!selectedBudgetId) {
      form.setValue('budget_mode', 'department_budget')
      return
    }
    const selected = budgets.find((item) => item.id === selectedBudgetId)
    form.setValue(
      'budget_mode',
      selected?.is_public || selected?.scope_type === 'public'
        ? 'public_budget'
        : 'department_budget'
    )
  }, [budgets, form, selectedBudgetId])

  const submitMutation = useMutation({
    mutationFn: async (values: QuotaRequestFormValues) =>
      requireServerSuccess(
        await submitQuotaRequest({
          tenant_id: Number(values.tenant_id) || undefined,
          department_id: Number(values.department_id),
          department_budget_id: Number(values.department_budget_id),
          budget_mode: values.budget_mode,
          requested_quota: Number(values.requested_quota),
          request_reason: values.request_reason.trim() || undefined,
        })
      ),
    onSuccess: async () => {
      if (selectedDepartmentId) {
        await queryClient.invalidateQueries({
          queryKey: quotaRequestQueryScopeKey(
            selectedDepartmentId,
            normalizedTenantId
          ),
        })
        await invalidateQuotaRequestGovernanceQueries(
          queryClient,
          selectedDepartmentId,
          normalizedTenantId
        )
      }
      form.setValue('requested_quota', 0)
      form.setValue('request_reason', '')
      toast.success(t('Quota request submitted'))
    },
    onError: (error) => handleEnterpriseApiError(error, t),
  })

  const handleDepartmentChange = (value: string | null) => {
    if (!value) return
    const departmentId = Number(value)
    const department = departments.find(
      (item) => item.department_id === departmentId
    )
    setSelectedDepartmentId(departmentId)
    form.setValue('department_id', departmentId)
    form.setValue('tenant_id', department?.tenant_id ?? 0)
    form.setValue('department_budget_id', 0)
    form.clearErrors('requested_quota')
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Department budget quota request')}</CardTitle>
        <CardDescription>
          {t('Choose a department and budget pool before submitting.')}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        {!user ? (
          <Empty className='min-h-[140px] border'>
            <EmptyHeader>
              <EmptyMedia variant='icon'>
                <Coins className='size-4' />
              </EmptyMedia>
              <EmptyTitle>{t('No current user')}</EmptyTitle>
              <EmptyDescription>
                {t('Sign in before submitting a quota request.')}
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : null}
        <Form {...form}>
          <form
            className='grid gap-4 md:grid-cols-2'
            onSubmit={form.handleSubmit((values) => {
              if (
                !selectedBudget ||
                !availableBudgetIds.includes(values.department_budget_id)
              ) {
                form.setError('department_budget_id', {
                  type: 'validate',
                  message: t('Choose a target budget pool'),
                })
                return
              }
              if (
                !Number.isFinite(selectedBudget.remaining) ||
                values.requested_quota > selectedBudget.remaining
              ) {
                form.setError('requested_quota', {
                  type: 'validate',
                  message:
                    selectedBudget.type === 'subscription'
                      ? t(
                          'Quota exceeds the available allocation for this subscription cycle'
                        )
                      : t(
                          'Quota exceeds the remaining balance of the budget pool'
                        ),
                })
                return
              }
              submitMutation.mutate(values)
            })}
          >
            <FormField
              control={form.control}
              name='department_id'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Target Department')}</FormLabel>
                  <Select
                    value={field.value ? String(field.value) : null}
                    onValueChange={handleDepartmentChange}
                  >
                    <FormControl>
                      <SelectTrigger>
                        <SelectValue
                          placeholder={t('Choose a target department')}
                        >
                          {currentDepartment ? (
                            <span className='block max-w-full truncate'>
                              {getEmployeeQuotaRequestDepartmentLabel(
                                currentDepartment
                              )}
                            </span>
                          ) : null}
                        </SelectValue>
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      {departments.map((item) => (
                        <SelectItem
                          key={item.id}
                          value={String(item.department_id)}
                        >
                          {getEmployeeQuotaRequestDepartmentLabel(item)}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='department_budget_id'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Target Budget Pool')}</FormLabel>
                  <Select
                    value={field.value ? String(field.value) : null}
                    onValueChange={(value) => {
                      field.onChange(Number(value))
                      form.clearErrors('requested_quota')
                    }}
                  >
                    <FormControl>
                      <SelectTrigger>
                        <SelectValue
                          placeholder={t('Choose a target budget pool')}
                        >
                          {selectedBudget
                            ? getQuotaRequestBudgetTriggerLabel(
                                selectedBudget,
                                t
                              )
                            : null}
                        </SelectValue>
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      {budgets.map((item) => (
                        <SelectItem
                          key={item.id}
                          value={String(item.id)}
                          disabled={!availableBudgetIds.includes(item.id)}
                          className='items-start py-2'
                        >
                          <QuotaRequestBudgetOption item={item} />
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='requested_quota'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Requested Quota')}</FormLabel>
                  <FormControl>
                    <QuotaAmountInput
                      value={field.value}
                      onChange={field.onChange}
                      ariaLabel={t('Requested Quota')}
                      fixedMode='amount'
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <div className='rounded-lg border p-3'>
              <div className='text-muted-foreground text-xs'>
                {t('Selected request scope')}
              </div>
              {selectedBudget ? (
                <QuotaRequestBudgetSummary item={selectedBudget} />
              ) : (
                <>
                  <div className='mt-1 text-sm font-medium'>
                    {currentDepartment?.department_name ??
                      t('No department selected')}
                  </div>
                  <div className='text-muted-foreground mt-1 text-xs'>
                    {t('No budget pool selected')}
                  </div>
                </>
              )}
            </div>
            <FormField
              control={form.control}
              name='request_reason'
              render={({ field }) => (
                <FormItem className='md:col-span-2'>
                  <FormLabel>{t('Request Reason')}</FormLabel>
                  <FormControl>
                    <Textarea
                      {...field}
                      value={field.value ?? ''}
                      placeholder={t('Optional request note')}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            {!departmentsQuery.isLoading && departments.length === 0 ? (
              <div className='md:col-span-2'>
                <Empty className='min-h-[140px] border'>
                  <EmptyHeader>
                    <EmptyMedia variant='icon'>
                      <Coins className='size-4' />
                    </EmptyMedia>
                    <EmptyTitle>{t('No requestable departments')}</EmptyTitle>
                    <EmptyDescription>
                      {t(
                        'You must be an active member of a department before submitting a quota request from wallet.'
                      )}
                    </EmptyDescription>
                  </EmptyHeader>
                </Empty>
              </div>
            ) : null}
            <div className='flex justify-end md:col-span-2'>
              <Button
                type='submit'
                disabled={
                  !user ||
                  !selectedDepartmentId ||
                  !capabilityQuery.data?.can_submit ||
                  submitMutation.isPending
                }
              >
                <Coins data-icon='inline-start' />
                {t('Submit quota request')}
              </Button>
            </div>
          </form>
        </Form>
      </CardContent>
    </Card>
  )
}

export async function invalidateQuotaRequestGovernanceQueries(
  queryClient: QueryClient,
  departmentId: number,
  tenantId: number
) {
  await Promise.all([
    queryClient.invalidateQueries({
      queryKey: governanceTimelineQueryKey(departmentId, tenantId),
    }),
    queryClient.invalidateQueries({
      queryKey: governanceNotificationQueryKey(departmentId, tenantId),
    }),
  ])
}
