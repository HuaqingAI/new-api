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
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { formatPricingAmount } from '@/features/model-pricing/currency'

import { costQueryKeys, listCostResources } from './api'
import { ResourceForm } from './components/resource-form'

export function CostResourceListPage(
  props: {
    embedded?: boolean
    onOpenResource?: (resourceId: number) => void
  } = {}
) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [creating, setCreating] = useState(false)
  const resources = useQuery({
    queryKey: costQueryKeys.resources(page),
    queryFn: () => listCostResources(page),
  })
  const content = (
    <div className='space-y-4'>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Resources remain billable without bound channels. Unused subscription fees are idle costs.'
        )}
      </p>
      {creating && (
        <Card>
          <CardHeader>
            <CardTitle>{t('Create resource')}</CardTitle>
          </CardHeader>
          <CardContent>
            <ResourceForm onCreated={() => setCreating(false)} />
          </CardContent>
        </Card>
      )}
      {resources.isLoading && <LoadingState />}
      {resources.error && (
        <ErrorState
          title={t('Unable to load paid resources')}
          onRetry={() => void resources.refetch()}
        />
      )}
      {resources.data && (
        <>
          <StaticDataTable
            data={resources.data.items}
            getRowKey={(resource) => resource.id}
            emptyContent={t('No paid resources yet')}
            columns={[
              {
                id: 'name',
                header: t('Name'),
                cell: (resource) =>
                  props.onOpenResource ? (
                    <Button
                      variant='link'
                      className='h-auto justify-start px-0 text-left whitespace-normal'
                      onClick={() => props.onOpenResource?.(resource.id)}
                    >
                      {resource.name} #{resource.id}
                    </Button>
                  ) : (
                    <Link
                      to='/channels/cost-resources/$resourceId'
                      params={{ resourceId: String(resource.id) }}
                      className='text-primary hover:underline'
                    >
                      {resource.name} #{resource.id}
                    </Link>
                  ),
              },
              {
                id: 'provider',
                header: t('Provider'),
                cell: (resource) => resource.provider_code,
              },
              {
                id: 'identity',
                header: t('Resource identity'),
                cell: (resource) => resource.identity_key,
              },
              {
                id: 'amount',
                header: t('Monthly cost (USD)'),
                className: 'text-right',
                cellClassName: 'text-right',
                cell: (resource) =>
                  formatPricingAmount(resource.monthly_amount_usd),
              },
              {
                id: 'status',
                header: t('Status'),
                cell: (resource) =>
                  resource.status === 'active' ? t('Active') : t('Archived'),
              },
            ]}
          />
          {(page > 1 || resources.data.total > resources.data.page_size) && (
            <div className='flex justify-end gap-2'>
              <Button
                variant='outline'
                disabled={page <= 1}
                onClick={() => setPage((value) => value - 1)}
              >
                {t('Previous')}
              </Button>
              <Button
                variant='outline'
                disabled={
                  page * resources.data.page_size >= resources.data.total
                }
                onClick={() => setPage((value) => value + 1)}
              >
                {t('Next')}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  )
  if (props.embedded) {
    return (
      <div className='space-y-4'>
        <div className='flex justify-end'>
          <Button onClick={() => setCreating((value) => !value)}>
            {creating ? t('Cancel') : t('Create resource')}
          </Button>
        </div>
        {content}
      </div>
    )
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Paid resources')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button variant='outline' render={<Link to='/channels' />}>
          {t('Back to channels')}
        </Button>
        <Button onClick={() => setCreating((value) => !value)}>
          {creating ? t('Cancel') : t('Create resource')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>{content}</SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
