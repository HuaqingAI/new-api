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
import type { CostCoverage } from '../types'

export function isCostCoverage(value: CostCoverage, from: number, to: number) {
  return (
    !!value &&
    value.requested_from === from &&
    value.requested_to === to &&
    typeof value.state === 'string' &&
    typeof value.readiness_token === 'string' &&
    typeof value.cost_revision === 'string' &&
    (value.retry_after_seconds === null ||
      (Number.isFinite(value.retry_after_seconds) &&
        value.retry_after_seconds > 0)) &&
    [
      value.required_hours,
      value.ready_hours,
      value.pending_hours,
      value.building_hours,
      value.dirty_hours,
      value.skipped_hours,
      value.failed_hours,
    ].every((count) => Number.isSafeInteger(count) && count >= 0)
  )
}

export function costCoveragePollInterval(coverage?: CostCoverage | null) {
  if (!coverage) return false
  if (coverage.retry_after_seconds !== null) return 8000
  return coverage.state === 'ready' ? 30_000 : false
}

export function needsCostCoverageRefresh(
  displayed: CostCoverage,
  current: CostCoverage
) {
  if (displayed.cost_revision !== current.cost_revision) return true
  if (displayed.readiness_token === current.readiness_token) return false
  return (
    current.required_hours > 0 &&
    current.ready_hours + current.skipped_hours === current.required_hours &&
    current.pending_hours === 0 &&
    current.building_hours === 0 &&
    current.dirty_hours === 0 &&
    current.failed_hours === 0
  )
}
