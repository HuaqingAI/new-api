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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'

import { CostResourceDetailPage } from './resource-detail-page'
import { CostResourceListPage } from './resource-list-page'

export function CostResourcesDialog(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  resourceId?: number
}) {
  const { t } = useTranslation()
  const [resourceId, setResourceId] = useState<number | null>(
    props.resourceId ?? null
  )
  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Paid resources')}
      contentClassName='sm:max-w-5xl'
      headerClassName='pr-10'
      contentHeight='min(72dvh, 760px)'
    >
      {resourceId === null ? (
        <CostResourceListPage embedded onOpenResource={setResourceId} />
      ) : (
        <CostResourceDetailPage
          key={resourceId}
          resourceId={resourceId}
          embedded
          onBack={() => setResourceId(null)}
        />
      )}
    </Dialog>
  )
}
