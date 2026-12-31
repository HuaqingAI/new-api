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
import { useQuery } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { toIntlLocale } from '@/i18n/languages'
import { formatUSDCost } from '@/lib/currency'
import { formatTimestamp } from '@/lib/format'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { getHoseQuotaRequestFlows } from '../api'
import { getHoseFlowStatusLabel } from '../lib/hose-quota-request'
import type { HoseFlowItem } from '../types'

export function HoseFlowSelector(props: {
  tenantId: number
  scope: string
  selected: HoseFlowItem | null
  disabled?: boolean
  onSelect: (item: HoseFlowItem) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [open, setOpen] = useState(false)
  const [state, setState] = useState('all')
  const [cursors, setCursors] = useState<string[]>([''])
  const cursor = cursors.at(-1) ?? ''
  const query = useQuery({
    queryKey: [
      'enterprise',
      'hose-quota-request',
      'flows',
      props.scope,
      state,
      cursor,
    ],
    queryFn: async () =>
      requireServerSuccess(
        await getHoseQuotaRequestFlows({
          tenant_id: props.tenantId,
          cursor: cursor || undefined,
          page_size: 20,
          state: state === 'all' ? undefined : state,
        })
      ).data,
    enabled: open,
    retry: false,
    staleTime: 30_000,
    meta: { errorToast: false },
  })
  const items = query.data?.items ?? []
  const states = [
    ['all', 'All statuses'],
    ['approving', 'Approving'],
    ['paid', 'Completed'],
    ['archived', 'Archived'],
    ['draft', 'Draft'],
    ['rejected', 'Rejected'],
    ['pending', 'Pending'],
  ]

  return (
    <>
      <Button
        type='button'
        variant='outline'
        disabled={props.disabled}
        onClick={() => setOpen(true)}
      >
        {props.selected ? props.selected.code : t('Choose a Hose application')}
      </Button>
      <Dialog
        open={open}
        onOpenChange={setOpen}
        title={t('Choose a Hose application')}
        contentClassName='sm:max-w-4xl'
        footer={
          <Button
            type='button'
            variant='outline'
            onClick={() => setOpen(false)}
          >
            {t('Close')}
          </Button>
        }
      >
        <div className='space-y-4'>
          <div className='flex flex-wrap items-end justify-end gap-3'>
            <Select
              value={state}
              onValueChange={(value) => {
                setState(value ?? 'all')
                setCursors([''])
              }}
              disabled={props.disabled}
            >
              <SelectTrigger aria-label={t('Hose application status')}>
                <SelectValue>
                  {t(
                    states.find(([value]) => value === state)?.[1] ??
                      'All statuses'
                  )}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {states.map(([value, label]) => (
                  <SelectItem key={value} value={value}>
                    {t(label)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              type='button'
              variant='outline'
              disabled={query.isFetching || props.disabled}
              onClick={() => void query.refetch()}
            >
              <RefreshCw className='size-4' aria-hidden='true' />
              {t('Refresh')}
            </Button>
          </div>
          {query.isLoading ? (
            <LoadingState message={t('Loading Hose applications')} />
          ) : null}
          {query.isError ? (
            <ErrorState
              description={getServerErrorMessage(query.error)}
              onRetry={() => void query.refetch()}
            />
          ) : null}
          {!query.isLoading && !query.isError ? (
            <RadioGroup
              aria-label={t('Hose application')}
              value={props.selected?.flow_id ?? ''}
              onValueChange={(value) => {
                const item = items.find((flow) => flow.flow_id === value)
                if (props.disabled || !item?.selectable) return
                props.onSelect(item)
                setOpen(false)
              }}
              disabled={props.disabled}
            >
              <StaticDataTable
                data={items}
                getRowKey={(item) => item.flow_id}
                emptyContent={
                  <EmptyState title={t('No Hose applications found')} />
                }
                columns={[
                  {
                    id: 'select',
                    header: t('Select'),
                    cell: (item) => (
                      <RadioGroupItem
                        value={item.flow_id}
                        disabled={!item.selectable || props.disabled}
                        aria-label={t('Select application {{code}}', {
                          code: item.code,
                        })}
                      />
                    ),
                  },
                  {
                    id: 'application',
                    header: t('Hose application'),
                    cell: (item) => (
                      <div className='max-w-60 whitespace-normal'>
                        <div className='font-medium'>{item.code}</div>
                        <div className='text-muted-foreground text-xs'>
                          {item.title}
                        </div>
                      </div>
                    ),
                  },
                  {
                    id: 'amount',
                    header: t('Requested amount (USD)'),
                    cell: (item) =>
                      item.currency === 'USD'
                        ? formatUSDCost(item.requested_amount_usd, locale)
                        : item.currency,
                  },
                  {
                    id: 'state',
                    header: t('Status'),
                    cell: (item) => (
                      <div className='whitespace-normal'>
                        {getHoseFlowStatusLabel(item.state, t)}
                        {!item.selectable ? (
                          <div className='text-muted-foreground text-xs'>
                            {t(
                              item.unavailable_code ===
                                'HOSE_FLOW_ALREADY_LINKED'
                                ? 'Already linked'
                                : 'This Hose application cannot be linked'
                            )}
                          </div>
                        ) : null}
                      </div>
                    ),
                  },
                  {
                    id: 'time',
                    header: t('Submitted At'),
                    cell: (item) =>
                      item.submitted_at
                        ? formatTimestamp(item.submitted_at)
                        : '-',
                  },
                ]}
              />
            </RadioGroup>
          ) : null}
          <div className='flex justify-end gap-2'>
            <Button
              type='button'
              variant='outline'
              disabled={cursors.length <= 1 || query.isFetching || props.disabled}
              onClick={() => {
                setCursors((current) => current.slice(0, -1))
              }}
            >
              {t('Previous page')}
            </Button>
            <Button
              type='button'
              variant='outline'
              disabled={
                !query.data?.has_more ||
                !query.data.next_cursor ||
                query.isFetching ||
                props.disabled
              }
              onClick={() => {
                const next = query.data?.next_cursor
                if (next) setCursors((current) => [...current, next])
              }}
            >
              {t('Next page')}
            </Button>
          </div>
        </div>
      </Dialog>
    </>
  )
}
