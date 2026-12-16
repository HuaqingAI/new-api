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
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'

import {
  syncActionLabel,
  syncFailureLabel,
  syncMessageLabel,
  syncObjectLabel,
  syncStatusLabel,
} from '../lib/sync-display'
import type { DingTalkSyncLog } from '../types'

export function DingTalkSyncLogTable(props: {
  logs: DingTalkSyncLog[]
  loading: boolean
  emptyMessage?: string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  if (props.loading) return <LoadingState className='min-h-28' />
  if (props.logs.length === 0) {
    return (
      <EmptyState
        className='min-h-28'
        title={props.emptyMessage ?? t('No DingTalk sync logs yet.')}
      />
    )
  }

  return (
    <div className='min-w-0 overflow-x-auto rounded-md border'>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t('Status')}</TableHead>
            <TableHead>{t('Object')}</TableHead>
            <TableHead>{t('Action')}</TableHead>
            <TableHead>{t('Message')}</TableHead>
            <TableHead>{t('Time')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.logs.map((log) => {
            const unchanged =
              log.action === 'skipped' && log.message.endsWith('_unchanged')
            return (
              <TableRow key={log.id}>
                <TableCell>
                  <Badge
                    variant={
                      log.status === 'failed' ? 'destructive' : 'outline'
                    }
                  >
                    {unchanged
                      ? t('Unchanged')
                      : t(syncStatusLabel(log.status))}
                  </Badge>
                </TableCell>
                <TableCell className='max-w-64 min-w-40 [overflow-wrap:anywhere] whitespace-normal'>
                  <div className='font-medium'>
                    {log.object_name || t(syncObjectLabel(log.object_type))}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t(syncObjectLabel(log.object_type))}
                    {log.object_external_id
                      ? ` #${log.object_external_id}`
                      : ''}
                  </div>
                </TableCell>
                <TableCell>
                  {unchanged ? t('Unchanged') : t(syncActionLabel(log.action))}
                </TableCell>
                <TableCell className='max-w-sm min-w-44 [overflow-wrap:anywhere] whitespace-normal'>
                  {log.status === 'failed' ? (
                    <>
                      {t(syncFailureLabel(log.message))}
                      <span className='text-muted-foreground mt-1 block text-xs'>
                        {log.message}
                      </span>
                    </>
                  ) : (
                    t(syncMessageLabel(log.message))
                  )}
                </TableCell>
                <TableCell className='whitespace-nowrap'>
                  {new Date(log.created_at * 1000).toLocaleString(locale)}
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </div>
  )
}
