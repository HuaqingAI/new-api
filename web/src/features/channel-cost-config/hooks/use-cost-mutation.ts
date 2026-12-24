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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { channelsQueryKeys } from '@/features/channels/lib/channel-actions'
import { enterpriseUsageQueryKey } from '@/features/enterprise-usage/api'
import { handleServerError } from '@/lib/handle-server-error'

import { costQueryKeys } from '../api'

export function useCostMutation<TInput, TResult>(
  mutationFn: (input: TInput) => Promise<TResult>,
  onSaved?: (result: TResult) => void
) {
  const client = useQueryClient()
  const { t } = useTranslation()
  return useMutation({
    mutationFn,
    onSuccess: (result) => {
      void client.invalidateQueries({ queryKey: costQueryKeys.all })
      void client.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      void client.invalidateQueries({ queryKey: enterpriseUsageQueryKey })
      toast.success(t('Saved successfully'))
      onSaved?.(result)
    },
    onError: (error) => {
      void client.invalidateQueries({ queryKey: costQueryKeys.all })
      void client.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      handleServerError(error, t('Failed to save cost configuration'))
    },
  })
}
