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

const subjectIdsSchema = z
  .array(z.string().regex(/^[1-9]\d*$/))
  .refine((ids) => new Set(ids).size === ids.length)

export const groupSelectableScopeSchema = z
  .object({
    mode: z.enum(['global', 'targeted']),
    user_ids: subjectIdsSchema,
    department_ids: subjectIdsSchema,
  })
  .refine((scope) => {
    const count = scope.user_ids.length + scope.department_ids.length
    return scope.mode === 'global' ? count === 0 : count > 0
  })

export const groupSelectableScopesSchema = z.record(
  z
    .string()
    .min(1)
    .refine((name) => name.trim() === name),
  groupSelectableScopeSchema
)

export type GroupSelectableScope = z.infer<typeof groupSelectableScopeSchema>

type GroupSettingValue = string | number | boolean

export async function saveGroupSettingsWithScopes(
  values: Record<string, GroupSettingValue>,
  baseline: Record<string, GroupSettingValue>,
  update: (option: {
    key: string
    value: GroupSettingValue
  }) => Promise<unknown>
): Promise<void> {
  // Persist restrictions before exposing new groups through UserUsableGroups.
  const keys = [
    'UserUsableGroupScopes',
    ...Object.keys(values).filter((key) => key !== 'UserUsableGroupScopes'),
  ]
  for (const key of keys) {
    if (values[key] === baseline[key]) continue
    const apiKey =
      key === 'GroupSpecialUsableGroup'
        ? 'group_ratio_setting.group_special_usable_group'
        : key
    await update({ key: apiKey, value: values[key] })
  }
}
