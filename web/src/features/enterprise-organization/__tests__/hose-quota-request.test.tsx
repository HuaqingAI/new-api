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
import { zodResolver } from '@hookform/resolvers/zod'
import {
  QueryClient,
  QueryClientProvider,
  useMutation,
} from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useForm, type Resolver } from 'react-hook-form'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from 'vitest'

import { Form } from '@/components/ui/form'
import enLocale from '@/i18n/locales/en.json'
import frLocale from '@/i18n/locales/fr.json'
import jaLocale from '@/i18n/locales/ja.json'
import ruLocale from '@/i18n/locales/ru.json'
import viLocale from '@/i18n/locales/vi.json'
import zhTWLocale from '@/i18n/locales/zh-TW.json'
import zhLocale from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  getHoseQuotaRequestFlow,
  getHoseQuotaRequestFlows,
  submitQuotaRequest,
} from '../api'
import { HoseQuotaRequestFields } from '../components/HoseQuotaRequestFields'
import { useHoseQuotaRequest } from '../hooks/use-hose-quota-request'
import {
  type QuotaRequestFormValues,
  createQuotaRequestSchema,
} from '../lib/form-schemas'

vi.mock('../api', async (original) => ({
  ...(await original<typeof import('../api')>()),
  getHoseQuotaRequestFlow: vi.fn(),
  getHoseQuotaRequestFlows: vi.fn(),
  submitQuotaRequest: vi.fn(),
}))

const request = {
  tenant_id: 0,
  department_id: 1,
  department_budget_id: 2,
  budget_mode: 'department_budget',
  requested_amount_usd: '1.00',
  request_reason: 'Model calls for development',
  hose_mode: 'create',
  hose_flow_id: '',
}

const i18n = createInstance()
beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: 'en',
    keySeparator: false,
    debug: false,
    resources: {
      en: enLocale,
      zhCN: zhLocale,
      zhTW: zhTWLocale,
      fr: frLocale,
      ja: jaLocale,
      ru: ruLocale,
      vi: viLocale,
    },
  })
})

describe('Hose quota request validation', () => {
  it('rejects a blank reason and a reason over 300 UTF-16 units', () => {
    const schema = createQuotaRequestSchema((key) => key)
    expect(schema.safeParse({ ...request, request_reason: '  ' }).success).toBe(
      false
    )
    expect(
      schema.safeParse({ ...request, request_reason: 'a'.repeat(301) }).success
    ).toBe(false)
    expect(
      schema.safeParse({ ...request, request_reason: 'a'.repeat(300) }).success
    ).toBe(true)
  })

  it('requires an explicit mode and an existing document for the existing mode', () => {
    const schema = createQuotaRequestSchema((key) => key)
    expect(schema.safeParse({ ...request, hose_mode: '' }).success).toBe(false)
    expect(
      schema.safeParse({ ...request, hose_mode: 'existing' }).success
    ).toBe(false)
    expect(
      schema.safeParse({
        ...request,
        hose_mode: 'existing',
        hose_flow_id: 'flow-1',
      }).success
    ).toBe(true)
  })

  it('requires a positive USD amount with at most two decimal places', () => {
    const schema = createQuotaRequestSchema((key) => key)
    for (const amount of ['0', '-1', '0.001', 'NaN', '1e3']) {
      expect(
        schema.safeParse({ ...request, requested_amount_usd: amount }).success
      ).toBe(false)
    }
    expect(
      schema.safeParse({ ...request, requested_amount_usd: '0.01' }).success
    ).toBe(true)
  })
})

const flow = {
  flow_id: 'flow-2',
  code: 'S002',
  title: 'HTH request',
  state: 'approving',
  requested_amount_usd: '12.34',
  currency: 'USD',
  request_reason: 'Existing project usage',
  created_at: 0,
  submitted_at: 0,
  selectable: true,
  unavailable_code: null,
}

function HoseFormFixture(props: { userId?: number }) {
  const form = useForm<QuotaRequestFormValues>({
    resolver: zodResolver(
      createQuotaRequestSchema((key) => key)
    ) as Resolver<QuotaRequestFormValues>,
    defaultValues: {
      ...request,
      budget_mode: 'department_budget',
      requested_amount_usd: '',
      request_reason: '',
      hose_mode: '',
    },
  })
  const workflow = useHoseQuotaRequest(form, props.userId ?? 1)
  const mutation = useMutation({ mutationFn: workflow.submit, retry: false })
  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit((values) => mutation.mutate(values))}>
        <HoseQuotaRequestFields
          form={form}
          workflow={workflow}
          submitting={mutation.isPending}
        />
        <button
          type='submit'
          disabled={!workflow.canSubmit || mutation.isPending}
        >
          Submit test request
        </button>
        {mutation.isSuccess ? <p>Request completed</p> : null}
        {mutation.isError ? (
          <p role='alert'>{getServerErrorMessage(mutation.error)}</p>
        ) : null}
        <button
          type='button'
          onClick={() =>
            form.setValue(
              'department_budget_id',
              form.getValues('department_budget_id') === 2 ? 3 : 2
            )
          }
        >
          Change budget pool
        </button>
      </form>
    </Form>
  )
}

function renderHoseForm() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const tree = (userId: number) => (
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <HoseFormFixture userId={userId} />
      </I18nextProvider>
    </QueryClientProvider>
  )
  const view = render(tree(1))
  return {
    ...view,
    changeUser: (userId: number) => view.rerender(tree(userId)),
  }
}

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.spyOn(api, 'get').mockRejectedValue(
    new Error('Unexpected preflight request')
  )
  vi.mocked(getHoseQuotaRequestFlows).mockResolvedValue({
    success: true,
    data: { items: [flow], has_more: false, next_cursor: null },
  })
  vi.mocked(getHoseQuotaRequestFlow).mockResolvedValue({
    success: true,
    data: { item: flow },
  })
  vi.mocked(submitQuotaRequest).mockResolvedValue({
    success: true,
    data: {
      item: { id: 7 } as never,
      hose_link: {
        flow_id: flow.flow_id,
        code: flow.code,
        state: flow.state,
        mode: 'create',
        requested_amount_usd: flow.requested_amount_usd,
      },
    },
  })
})

afterEach(() => {
  cleanup()
  vi.resetAllMocks()
  vi.restoreAllMocks()
})

describe('Hose request form interaction', () => {
  it('does not preflight on initialization or budget changes and only loads existing applications on demand', async () => {
    const user = userEvent.setup()
    renderHoseForm()
    expect(api.get).not.toHaveBeenCalled()
    expect(getHoseQuotaRequestFlows).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Change budget pool' }))
    expect(api.get).not.toHaveBeenCalled()
    expect(getHoseQuotaRequestFlows).not.toHaveBeenCalled()
    await user.click(
      screen.getByRole('radio', { name: 'Yes, link an existing application' })
    )
    expect(getHoseQuotaRequestFlows).not.toHaveBeenCalled()
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    await screen.findByRole('radio', { name: 'Select application S002' })
    expect(getHoseQuotaRequestFlows).toHaveBeenCalledWith(
      expect.objectContaining({ tenant_id: 0 })
    )
    expect(api.get).not.toHaveBeenCalled()
  })

  it('checks configuration only on submission and closes the pending dialog before showing a failure', async () => {
    let finish: (() => void) | undefined
    const pending = new Promise<void>((resolve) => {
      finish = resolve
    })
    vi.mocked(submitQuotaRequest).mockImplementationOnce(async () => {
      await pending
      return {
        success: false,
        message: 'Hose integration is not configured',
        require_manual_check: false,
      } as never
    })
    const user = userEvent.setup()
    renderHoseForm()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(api.get).not.toHaveBeenCalled()
    expect(submitQuotaRequest).not.toHaveBeenCalled()
    await user.click(
      screen.getByRole('radio', { name: 'No, create a Hose application' })
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Requested amount (USD)' }),
      '1.23'
    )
    await user.type(
      screen.getByRole('textbox', { name: /Request Reason/ }),
      'Development'
    )
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await user.click(
      screen.getByRole('button', { name: 'Submit test request' })
    )
    expect(
      await screen.findByRole('dialog', { name: 'Submitting quota request' })
    ).toBeVisible()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    finish?.()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Hose integration is not configured'
    )
    expect(
      screen.queryByRole('dialog', { name: 'Submitting quota request' })
    ).not.toBeInTheDocument()
    expect(submitQuotaRequest).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Request completed')).not.toBeInTheDocument()
    expect(api.get).not.toHaveBeenCalled()
  })

  it('reuses the current page for 30 seconds and reloads it when reopened after expiry', async () => {
    const now = Date.now()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(now)
    const user = userEvent.setup()
    renderHoseForm()
    await user.click(
      screen.getByRole('radio', { name: 'Yes, link an existing application' })
    )
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    await screen.findByRole('radio', { name: 'Select application S002' })
    await user.click(screen.getByText('Close', { selector: 'button' }))
    clock.mockReturnValue(now + 29_999)
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    expect(
      await screen.findByRole('radio', { name: 'Select application S002' })
    ).toBeVisible()
    expect(getHoseQuotaRequestFlows).toHaveBeenCalledTimes(1)
    await user.click(screen.getByText('Close', { selector: 'button' }))
    vi.mocked(getHoseQuotaRequestFlows).mockResolvedValueOnce({
      success: true,
      data: {
        items: [{ ...flow, flow_id: 'flow-3', code: 'S003' }],
        has_more: false,
        next_cursor: null,
      },
    })
    clock.mockReturnValue(now + 30_001)
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    expect(
      await screen.findByRole('radio', { name: 'Select application S003' })
    ).toBeVisible()
    expect(getHoseQuotaRequestFlows).toHaveBeenCalledTimes(2)
  })

  it('refreshes a fresh cached page on demand and disables refresh while fetching', async () => {
    const user = userEvent.setup()
    renderHoseForm()
    await user.click(
      screen.getByRole('radio', { name: 'Yes, link an existing application' })
    )
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    await screen.findByRole('radio', { name: 'Select application S002' })
    let finish: (() => void) | undefined
    const pending = new Promise<void>((resolve) => {
      finish = resolve
    })
    vi.mocked(getHoseQuotaRequestFlows).mockImplementationOnce(async () => {
      await pending
      return {
        success: true,
        data: {
          items: [{ ...flow, flow_id: 'flow-3', code: 'S003' }],
          has_more: false,
          next_cursor: null,
        },
      }
    })
    const refresh = screen.getByRole('button', { name: 'Refresh' })
    await user.click(refresh)
    expect(refresh).toBeDisabled()
    expect(getHoseQuotaRequestFlows).toHaveBeenCalledTimes(2)
    expect(submitQuotaRequest).not.toHaveBeenCalled()
    finish?.()
    expect(
      await screen.findByRole('radio', { name: 'Select application S003' })
    ).toBeVisible()
    expect(refresh).toBeEnabled()
    expect(
      screen.queryByRole('radio', { name: 'Select application S002' })
    ).not.toBeInTheDocument()
  })

  it.each(['create', 'existing'] as const)(
    "invalidates the submitting user's cached budget pages after %s succeeds and preserves other users' pages",
    async (mode) => {
      const user = userEvent.setup()
      const view = renderHoseForm()
      view.changeUser(10)
      await user.click(
        screen.getByRole('radio', { name: 'Yes, link an existing application' })
      )
      await user.click(
        screen.getByRole('button', { name: 'Choose a Hose application' })
      )
      await screen.findByRole('radio', { name: 'Select application S002' })
      await user.click(screen.getByText('Close', { selector: 'button' }))
      view.changeUser(1)
      await user.click(
        screen.getByRole('radio', { name: 'Yes, link an existing application' })
      )
      await user.click(
        screen.getByRole('button', { name: 'Choose a Hose application' })
      )
      await screen.findByRole('radio', { name: 'Select application S002' })
      await user.click(screen.getByText('Close', { selector: 'button' }))
      await user.click(
        screen.getByRole('button', { name: 'Change budget pool' })
      )
      await user.click(
        screen.getByRole('radio', { name: 'Yes, link an existing application' })
      )
      await user.click(
        screen.getByRole('button', { name: 'Choose a Hose application' })
      )
      await screen.findByRole('radio', { name: 'Select application S002' })
      expect(getHoseQuotaRequestFlows).toHaveBeenCalledTimes(3)
      if (mode === 'existing') {
        await user.click(
          screen.getByRole('radio', { name: 'Select application S002' })
        )
      } else {
        await user.click(screen.getByText('Close', { selector: 'button' }))
        await user.click(
          screen.getByRole('radio', { name: 'No, create a Hose application' })
        )
        await user.type(
          screen.getByRole('textbox', { name: 'Requested amount (USD)' }),
          '1'
        )
        await user.type(
          screen.getByRole('textbox', { name: /Request Reason/ }),
          'Development'
        )
      }
      await user.click(
        screen.getByRole('button', { name: 'Submit test request' })
      )
      await screen.findByText('Request completed')
      expect(getHoseQuotaRequestFlows).toHaveBeenCalledTimes(3)
      vi.mocked(getHoseQuotaRequestFlows).mockResolvedValue({
        success: true,
        data: {
          items: [
            {
              ...flow,
              selectable: false,
              unavailable_code: 'HOSE_FLOW_ALREADY_LINKED',
            },
          ],
          has_more: false,
          next_cursor: null,
        },
      })
      if (mode === 'create') {
        await user.click(
          screen.getByRole('radio', {
            name: 'Yes, link an existing application',
          })
        )
      }
      await user.click(
        screen.getByRole('button', {
          name: mode === 'existing' ? 'S002' : 'Choose a Hose application',
        })
      )
      await waitFor(() =>
        expect(
          screen.getByRole('radio', { name: 'Select application S002' })
        ).toHaveAttribute('aria-disabled', 'true')
      )
      await user.click(screen.getByText('Close', { selector: 'button' }))
      await user.click(
        screen.getByRole('button', { name: 'Change budget pool' })
      )
      await user.click(
        screen.getByRole('radio', { name: 'Yes, link an existing application' })
      )
      await user.click(
        screen.getByRole('button', { name: 'Choose a Hose application' })
      )
      await waitFor(() =>
        expect(
          screen.getByRole('radio', { name: 'Select application S002' })
        ).toHaveAttribute('aria-disabled', 'true')
      )
      expect(getHoseQuotaRequestFlows).toHaveBeenCalledTimes(5)
      await user.click(screen.getByText('Close', { selector: 'button' }))
      view.changeUser(10)
      await user.click(
        screen.getByRole('radio', { name: 'Yes, link an existing application' })
      )
      await user.click(
        screen.getByRole('button', { name: 'Choose a Hose application' })
      )
      expect(
        await screen.findByRole('radio', { name: 'Select application S002' })
      ).not.toHaveAttribute('aria-disabled', 'true')
      expect(getHoseQuotaRequestFlows).toHaveBeenCalledTimes(5)
    }
  )

  it.each(['USD', 'CNY', 'CUSTOM', 'TOKENS'] as const)(
    'submits USD unchanged when the site display is %s',
    async (display) => {
      useSystemConfigStore.getState().setConfig({
        currency: {
          ...useSystemConfigStore.getState().config.currency,
          quotaDisplayType: display,
          usdExchangeRate: 7,
        },
      })
      const user = userEvent.setup()
      renderHoseForm()
      await user.click(
        await screen.findByRole('radio', {
          name: 'No, create a Hose application',
        })
      )
      await user.type(
        screen.getByRole('textbox', { name: 'Requested amount (USD)' }),
        '1.23'
      )
      await user.type(
        screen.getByRole('textbox', { name: /Request Reason/ }),
        'Development'
      )
      await user.click(
        screen.getByRole('button', { name: 'Submit test request' })
      )
      await screen.findByText('Request completed')
      expect(submitQuotaRequest).toHaveBeenCalledWith(
        expect.objectContaining({
          requested_amount_usd: '1.23',
          request_reason: 'Development',
          hose: { mode: 'create' },
          idempotency_key: expect.any(String),
        })
      )
      expect(vi.mocked(submitQuotaRequest).mock.calls[0][0]).not.toHaveProperty(
        'requested_quota'
      )
    }
  )

  it('selects a later page item and locks its amount and reason without fetching detail', async () => {
    vi.mocked(getHoseQuotaRequestFlows).mockImplementation(async (params) => ({
      success: true,
      data: params.cursor
        ? { items: [flow], has_more: false, next_cursor: null }
        : { items: [], has_more: true, next_cursor: 'page-2' },
    }))
    const user = userEvent.setup()
    renderHoseForm()
    await user.click(
      await screen.findByRole('radio', {
        name: 'Yes, link an existing application',
      })
    )
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Next page' }))
    await user.click(
      await within(dialog).findByRole('radio', {
        name: 'Select application S002',
      })
    )
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(getHoseQuotaRequestFlow).not.toHaveBeenCalled()
    expect(
      screen.getByRole('textbox', { name: 'Requested amount (USD)' })
    ).toHaveValue('12.34')
    expect(
      screen.getByRole('textbox', { name: 'Requested amount (USD)' })
    ).toBeDisabled()
    expect(screen.getByRole('textbox', { name: /Request Reason/ })).toHaveValue(
      flow.request_reason
    )
    expect(
      screen.getByRole('textbox', { name: /Request Reason/ })
    ).toHaveAttribute('readonly')
    await user.click(
      screen.getByRole('button', { name: 'Submit test request' })
    )
    await screen.findByText('Request completed')
    expect(submitQuotaRequest).toHaveBeenCalledWith(
      expect.objectContaining({
        requested_amount_usd: '12.34',
        request_reason: flow.request_reason,
        hose: { mode: 'existing', flow_id: 'flow-2' },
      })
    )
    expect(getHoseQuotaRequestFlow).not.toHaveBeenCalled()
  })

  it('shows a query failure without pretending there are no applications', async () => {
    vi.mocked(getHoseQuotaRequestFlows).mockRejectedValue(
      new Error('Remote list unavailable')
    )
    const user = userEvent.setup()
    renderHoseForm()
    await user.click(
      await screen.findByRole('radio', {
        name: 'Yes, link an existing application',
      })
    )
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    await screen.findByRole('button', { name: 'Retry' })
    expect(
      screen.queryByText('No Hose applications found')
    ).not.toBeInTheDocument()
    expect(submitQuotaRequest).not.toHaveBeenCalled()
  })

  it('disables a previously linked application and prevents selection', async () => {
    vi.mocked(getHoseQuotaRequestFlows).mockResolvedValue({
      success: true,
      data: {
        items: [
          {
            ...flow,
            selectable: false,
            unavailable_code: 'HOSE_FLOW_ALREADY_LINKED',
          },
        ],
        has_more: false,
        next_cursor: null,
      },
    })
    const user = userEvent.setup()
    renderHoseForm()
    await user.click(
      await screen.findByRole('radio', {
        name: 'Yes, link an existing application',
      })
    )
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    const option = await screen.findByRole('radio', {
      name: 'Select application S002',
    })
    expect(option).toHaveAttribute('aria-disabled', 'true')
    await user.click(option)
    expect(getHoseQuotaRequestFlow).not.toHaveBeenCalled()
    expect(screen.getByText('Already linked')).toBeVisible()
  })

  it('clears the selected application when the authenticated user changes', async () => {
    const user = userEvent.setup()
    const view = renderHoseForm()
    await user.click(
      await screen.findByRole('radio', {
        name: 'Yes, link an existing application',
      })
    )
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    await user.click(
      await screen.findByRole('radio', { name: 'Select application S002' })
    )
    await waitFor(() =>
      expect(
        screen.getByRole('textbox', { name: 'Requested amount (USD)' })
      ).toHaveValue('12.34')
    )
    view.changeUser(2)
    await waitFor(() =>
      expect(
        screen.getByRole('textbox', { name: 'Requested amount (USD)' })
      ).toHaveValue('')
    )
    expect(
      screen.queryByRole('button', { name: 'S002' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('radio', { name: 'Yes, link an existing application' })
    ).toHaveAttribute('aria-checked', 'false')
  })

  it('keeps the submission dialog open until one pending request completes and disables edits', async () => {
    let finish: (() => void) | undefined
    const pending = new Promise<void>((resolve) => {
      finish = resolve
    })
    vi.mocked(submitQuotaRequest).mockImplementationOnce(async () => {
      await pending
      return {
        success: true,
        data: {
          item: { id: 8 } as never,
          hose_link: {
            flow_id: 'flow-2',
            code: 'S002',
            state: 'approving',
            mode: 'create',
            requested_amount_usd: '1.00',
          },
        },
      }
    })
    const user = userEvent.setup()
    renderHoseForm()
    await user.click(
      await screen.findByRole('radio', {
        name: 'No, create a Hose application',
      })
    )
    const amount = screen.getByRole('textbox', {
      name: 'Requested amount (USD)',
    })
    const reason = screen.getByRole('textbox', { name: /Request Reason/ })
    await user.type(amount, '1')
    await user.type(reason, 'Development')
    await user.dblClick(
      screen.getByRole('button', { name: 'Submit test request' })
    )
    expect(submitQuotaRequest).toHaveBeenCalledTimes(1)
    const dialog = await screen.findByRole('dialog', {
      name: 'Submitting quota request',
    })
    expect(dialog).toBeVisible()
    expect(within(dialog).getByRole('status')).toHaveTextContent(
      'Submitting quota request'
    )
    expect(within(dialog).getByRole('status')).toHaveAttribute(
      'aria-busy',
      'true'
    )
    expect(
      within(dialog).queryByRole('button', { name: 'Close' })
    ).not.toBeInTheDocument()
    expect(amount).toBeDisabled()
    expect(reason).toBeDisabled()
    await user.keyboard('{Escape}')
    expect(dialog).toBeVisible()
    await user.click(document.body)
    expect(dialog).toBeVisible()
    expect(submitQuotaRequest).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Request completed')).not.toBeInTheDocument()
    finish?.()
    await screen.findByText('Request completed')
    expect(
      screen.queryByRole('dialog', { name: 'Submitting quota request' })
    ).not.toBeInTheDocument()
  })

  it('blocks automatic new creation after an uncertain response but lets the user link the existing application', async () => {
    vi.mocked(submitQuotaRequest).mockResolvedValueOnce({
      success: false,
      require_manual_check: true,
      hose_code: 'S002',
      message: 'Check Hose',
    } as never)
    const user = userEvent.setup()
    renderHoseForm()
    await user.click(
      await screen.findByRole('radio', {
        name: 'No, create a Hose application',
      })
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Requested amount (USD)' }),
      '1'
    )
    await user.type(
      screen.getByRole('textbox', { name: /Request Reason/ }),
      'Development'
    )
    await user.click(
      screen.getByRole('button', { name: 'Submit test request' })
    )
    await screen.findByText(/Submission result requires manual verification/)
    expect(
      screen.getByRole('button', { name: 'Submit test request' })
    ).toBeDisabled()
    expect(submitQuotaRequest).toHaveBeenCalledTimes(1)
    await user.click(
      screen.getByRole('radio', { name: 'Yes, link an existing application' })
    )
    await user.click(
      screen.getByRole('button', { name: 'Choose a Hose application' })
    )
    await user.click(
      await screen.findByRole('radio', { name: 'Select application S002' })
    )
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Submit test request' })
      ).toBeEnabled()
    )
  })
})

describe('Hose application field locales', () => {
  it.each(['en', 'zhCN', 'zhTW', 'fr', 'ru', 'ja', 'vi', 'invalid-language'])(
    'renders application fields without wallet totals with locale %s',
    async (language) => {
      await i18n.changeLanguage(language)
      renderHoseForm()
      expect(
        await screen.findByRole('textbox', {
          name: i18n.t('Requested amount (USD)'),
        })
      ).toBeVisible()
      expect(
        screen.getByRole('textbox', {
          name: new RegExp(i18n.t('Request Reason')),
        })
      ).toBeVisible()
      expect(
        screen.queryByText(i18n.t('Total wallet usage (USD)'))
      ).not.toBeInTheDocument()
      expect(
        screen.queryByText(i18n.t('Total wallet remaining (USD)'))
      ).not.toBeInTheDocument()
    }
  )
})
