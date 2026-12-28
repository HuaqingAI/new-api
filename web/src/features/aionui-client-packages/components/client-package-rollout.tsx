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
import { useMutation, useQuery } from '@tanstack/react-query'
import { type ReactNode, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { UserDepartmentScopeFields } from '@/components/user-department-scope-fields'

import {
  type AionUiClientPackage,
  type AionUiClientPackageRollout,
  getClientPackageRollout,
  updateClientPackageRollout,
} from '../api'
import {
  clientPackageRolloutScopes,
  defaultClientPackageRollout,
  type ClientPackageRolloutFormValue,
} from '../rollout'

export function ClientPackageRolloutFields(props: {
  disabled?: boolean
  onChange: (value: ClientPackageRolloutFormValue) => void
  value: ClientPackageRolloutFormValue
}) {
  const { t } = useTranslation()
  return (
    <UserDepartmentScopeFields
      disabled={props.disabled}
      label={t('Release rollout')}
      description={t(
        'Choose who can discover this client update after it is published.'
      )}
      value={{
        mode: props.value.rolloutMode,
        userIds: props.value.userIds,
        departmentIds: props.value.departmentIds,
      }}
      onChange={(value) =>
        props.onChange({
          rolloutMode: value.mode,
          userIds: value.userIds,
          departmentIds: value.departmentIds,
        })
      }
    />
  )
}

export function ClientPackageRolloutDialog(props: {
  item: AionUiClientPackage | null
  onClose: () => void
  onUpdated: () => void
}) {
  const { t } = useTranslation()
  const item = props.item
  const packageID = item?.id
  const [value, setValue] = useState<ClientPackageRolloutFormValue>(
    defaultClientPackageRollout
  )
  const rolloutQuery = useQuery({
    queryKey: ['aionui-client-packages', 'rollout', packageID],
    queryFn: async () => {
      if (!packageID) {
        return null
      }
      const result = await getClientPackageRollout(packageID)
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Request failed'))
      }
      return result.data
    },
    enabled: packageID != null,
  })

  useEffect(() => {
    if (!packageID) {
      setValue(defaultClientPackageRollout)
      return
    }
    if (rolloutQuery.data) {
      setValue(rolloutFormValue(rolloutQuery.data))
    }
  }, [packageID, rolloutQuery.data])

  const updateMutation = useMutation({
    mutationFn: async () => {
      if (!item) {
        throw new Error(t('Request failed'))
      }
      const result = await updateClientPackageRollout(item.id, {
        rollout_mode: value.rolloutMode,
        scopes: clientPackageRolloutScopes(value),
      })
      if (!result.success) {
        throw new Error(result.message || t('Request failed'))
      }
      return result
    },
    onSuccess: () => {
      toast.success(t('Release rollout updated'))
      props.onUpdated()
      props.onClose()
    },
    onError: (error) => {
      toast.error(error instanceof Error ? error.message : t('Request failed'))
    },
  })
  const scopeCount = value.userIds.length + value.departmentIds.length
  const submitDisabled =
    rolloutQuery.isLoading ||
    rolloutQuery.isError ||
    updateMutation.isPending ||
    (value.rolloutMode === 'targeted' && scopeCount === 0)
  let rolloutContent: ReactNode
  if (rolloutQuery.isLoading) {
    rolloutContent = (
      <div className='text-muted-foreground py-6 text-center text-sm'>
        {t('Loading...')}
      </div>
    )
  } else if (rolloutQuery.isError) {
    rolloutContent = (
      <div className='text-destructive py-6 text-center text-sm'>
        {rolloutQuery.error instanceof Error
          ? rolloutQuery.error.message
          : t('Request failed')}
      </div>
    )
  } else {
    rolloutContent = (
      <ClientPackageRolloutFields
        disabled={updateMutation.isPending}
        onChange={setValue}
        value={value}
      />
    )
  }

  return (
    <Dialog
      open={packageID != null}
      onOpenChange={(open) => !open && props.onClose()}
      title={t('Edit release rollout')}
      description={
        item
          ? t('Manage which users can discover version {{version}}.', {
              version: item.version,
            })
          : undefined
      }
      footer={
        <>
          <Button variant='outline' onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button
            disabled={submitDisabled}
            onClick={() => updateMutation.mutate()}
          >
            {updateMutation.isPending ? t('Saving...') : t('Save')}
          </Button>
        </>
      }
    >
      {rolloutContent}
    </Dialog>
  )
}

function rolloutFormValue(
  rollout: AionUiClientPackageRollout
): ClientPackageRolloutFormValue {
  return {
    rolloutMode: rollout.rollout_mode,
    userIds: rollout.scopes
      .filter((scope) => scope.subject_type === 'user')
      .map((scope) => scope.subject_id),
    departmentIds: rollout.scopes
      .filter((scope) => scope.subject_type === 'department')
      .map((scope) => scope.subject_id),
  }
}
