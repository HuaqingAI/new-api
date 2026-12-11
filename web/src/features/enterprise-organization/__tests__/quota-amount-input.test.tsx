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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { QuotaAmountInput } from '../quota-amount-controls'

beforeEach(() => {
  localStorage.clear()
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})

afterEach(() => {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
  localStorage.clear()
})

function ControlledQuotaInput(props: { onChange: (value: string) => void }) {
  const [value, setValue] = useState('1000000')
  return (
    <QuotaAmountInput
      value={value}
      onChange={(nextValue) => {
        setValue(nextValue)
        props.onChange(nextValue)
      }}
      ariaLabel='Total Quota'
    />
  )
}

it.each([
  { quota: 0, amount: '0' },
  { quota: 1_000_000, amount: '2' },
  { quota: 1, amount: '0.000002' },
  { quota: '', amount: '' },
  { quota: undefined, amount: '' },
])(
  'defaults to amount view for quota $quota before effects run',
  ({ quota, amount }) => {
    const container = document.createElement('div')
    container.innerHTML = renderToStaticMarkup(
      <QuotaAmountInput
        value={quota}
        onChange={vi.fn()}
        ariaLabel='Total Quota'
      />
    )
    const input = within(container).getByRole('textbox', {
      name: 'Total Quota',
    })
    const buttons = within(container).getAllByRole('button')

    expect(buttons[0]).toHaveAccessibleName('Amount view')
    expect(buttons[1]).toHaveAccessibleName('Quota view')
    expect(
      within(container).getByRole('button', { name: 'Amount view' })
    ).toHaveAttribute('aria-pressed', 'true')
    expect(
      within(container).getByRole('button', { name: 'Quota view' })
    ).toHaveAttribute('aria-pressed', 'false')
    expect(input).toHaveValue(amount)
    expect(input).toHaveAttribute('inputmode', 'decimal')
  }
)

it('submits quota units when entering an amount in the default view', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(<ControlledQuotaInput onChange={onChange} />)
  const input = screen.getByRole('textbox', { name: 'Total Quota' })

  await user.clear(input)
  await user.type(input, '2.5')

  expect(input).toHaveValue('2.5')
  expect(onChange).toHaveBeenLastCalledWith('1250000')
})

it('preserves the quota when switching from amount to quota and back with the keyboard', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(<ControlledQuotaInput onChange={onChange} />)
  const input = screen.getByRole('textbox', { name: 'Total Quota' })

  await user.tab()
  await user.tab()
  await user.keyboard('{Enter}')

  expect(screen.getByRole('button', { name: 'Quota view' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(input).toHaveValue('1000000')
  expect(input).toHaveAttribute('inputmode', 'numeric')
  expect(onChange).toHaveBeenLastCalledWith('1000000')

  await user.tab({ shift: true })
  await user.keyboard('{Enter}')

  expect(screen.getByRole('button', { name: 'Amount view' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(input).toHaveValue('2')
  expect(onChange).toHaveBeenLastCalledWith('1000000')
})

it('keeps amount view selected when an existing quota is updated externally', () => {
  const onChange = vi.fn()
  const { rerender } = render(
    <QuotaAmountInput
      value={1_000_000}
      onChange={onChange}
      ariaLabel='Total Quota'
    />
  )

  rerender(
    <QuotaAmountInput
      value={250_000}
      onChange={onChange}
      ariaLabel='Total Quota'
    />
  )

  expect(screen.getByRole('textbox', { name: 'Total Quota' })).toHaveValue(
    '0.5'
  )
  expect(screen.getByRole('button', { name: 'Amount view' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(onChange).not.toHaveBeenCalled()
})

it.each([
  { mode: 'quota' as const, expected: '1000000' },
  { mode: 'amount' as const, expected: '2' },
])('honors fixed $mode mode on the first render', ({ mode, expected }) => {
  const container = document.createElement('div')
  container.innerHTML = renderToStaticMarkup(
    <QuotaAmountInput
      value={1_000_000}
      onChange={vi.fn()}
      fixedMode={mode}
      ariaLabel='Total Quota'
    />
  )

  expect(
    within(container).getByRole('textbox', { name: 'Total Quota' })
  ).toHaveValue(expected)
  expect(within(container).queryByRole('button')).not.toBeInTheDocument()
})
