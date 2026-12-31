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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, test } from 'vitest'

import i18n from '@/i18n/config'

import { Wallet } from '..'

describe('Wallet funding layout', () => {
  test('shows subscriptions before add funds in equal-height desktop columns and stacks on narrow screens', () => {
    const container = document.createElement('div')
    container.innerHTML = renderToStaticMarkup(
      <QueryClientProvider client={new QueryClient()}>
        <I18nextProvider i18n={i18n}>
          <Wallet />
        </I18nextProvider>
      </QueryClientProvider>
    )

    const addFunds = container.querySelector('#wallet-add-funds')
    const fundingLayout = addFunds?.parentElement

    expect(addFunds).not.toBeNull()
    expect(fundingLayout).toHaveClass(
      'grid',
      'grid-cols-1',
      'xl:grid-cols-2',
      'items-stretch',
      '[&>*]:min-w-0'
    )
    expect(fundingLayout?.children).toHaveLength(2)
    expect(fundingLayout?.firstElementChild).toHaveAttribute(
      'data-slot',
      'card'
    )
    expect(fundingLayout?.lastElementChild).toBe(addFunds)
    expect(addFunds).toHaveClass('grid', 'scroll-mt-4', 'xl:only:col-span-2')
    expect(addFunds?.firstElementChild).toHaveAttribute('data-slot', 'card')
  })
})
