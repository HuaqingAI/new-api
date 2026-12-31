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
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance, type i18n } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { useAuthStore } from '@/stores/auth-store'

import { HoseUseDocsPage } from '../hose-use-page'

vi.mock('@/components/theme-switch', () => ({
  ThemeSwitch: () => <button type='button'>Theme</button>,
}))

vi.mock('@/hooks/use-system-config', () => ({
  useSystemConfig: () => ({
    systemName: 'HTH Gateway',
    logo: '/logo.png',
    loading: false,
    logoLoaded: true,
  }),
}))

const clipboardDescriptor = Object.getOwnPropertyDescriptor(
  navigator,
  'clipboard'
)
const execCommandDescriptor = Object.getOwnPropertyDescriptor(
  document,
  'execCommand'
)
let language: i18n
let queryClient: QueryClient

beforeEach(async () => {
  localStorage.clear()
  useAuthStore.getState().auth.reset()
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  queryClient.setQueryData(['status'], { HeaderNavModules: {} })
  queryClient.setQueryData(['notice'], { success: true, data: '' })
  language = createInstance()
  await language.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: 'en',
    keySeparator: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useAuthStore.getState().auth.reset()
  language.off('languageChanged')
  if (clipboardDescriptor) {
    Object.defineProperty(navigator, 'clipboard', clipboardDescriptor)
  } else {
    Reflect.deleteProperty(navigator, 'clipboard')
  }
  if (execCommandDescriptor) {
    Object.defineProperty(document, 'execCommand', execCommandDescriptor)
  } else {
    Reflect.deleteProperty(document, 'execCommand')
  }
  localStorage.clear()
})

function renderHoseUsePage() {
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory({ initialEntries: ['/docs/hose-use'] }),
  })
  return render(
    <I18nextProvider i18n={language}>
      <QueryClientProvider client={queryClient}>
        <RouterContextProvider router={router}>
          <HoseUseDocsPage />
        </RouterContextProvider>
      </QueryClientProvider>
    </I18nextProvider>
  )
}

describe('Hose Skill usage guide', () => {
  it('previews and copies the exact Chinese Skill installation instructions', async () => {
    const user = userEvent.setup()
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    await language.changeLanguage('zh')
    renderHoseUsePage()
    const prompt = screen.getByRole('region', {
      name: language.t('Installation prompt'),
    })
    const expectedPrompt = `请帮我在这台电脑上安装 hose-use（合思费控 Skill），安装到当前 Codex 能识别的用户级技能目录，以便在不同项目中使用。

安装包下载地址：
https://hqdtc.oss-us-west-1.aliyuncs.com/hth-skills/hose-use/skill/hose-use.zip

发布版本：1.0.4

请直接执行能够完成的检查、下载、安装和离线校验，并遵循以下要求：

1. 先确认当前运行 Codex 的系统为 Windows，并检查可用的 Python 3 命令。当前官方推荐的用户级技能目录是用户主目录下的 .agents/skills。Windows 通常对应 %USERPROFILE%\\.agents\\skills。

2. 检查是否已经安装同名 hose-use Skill。如果当前 Codex 已明确识别另一个兼容的用户级技能位置，先确认该位置再处理，不要把同名 Skill 同时安装到多个目录。相同版本且内容一致时保留已有安装；需要更新时先备份已有目录，备份必须放在 Codex 不扫描的目录中，不能放在 .agents/skills 等活动技能目录内，以免备份被识别为同名 Skill。

3. 最后报告：实际安装目录、Skill 版本、下载检查结果、Python 版本、离线检查结果、是否有旧版本备份，以及还有什么步骤尚未完成。Codex 通常会自动发现新增 Skill；CLI 或 IDE 可通过 /skills 或 $hose-use 检查，桌面客户端可在 Skills 侧栏查看。如果当前会话未显示，请按当前客户端说明检查，必要时重启 Codex后再试。

4. 给我一条安装完成后可以发送的示例，例如：使用 $hose-use 查看我的待审批单据。

如果当前会话不能访问网络、不能操作本机文件或不能写入用户级技能目录，请明确说明受限的步骤，并提供对应的手动操作方法，不要声称已经完成未执行的操作。`

    expect(prompt.textContent).toBe(expectedPrompt)

    await user.click(
      screen.getByRole('button', { name: language.t('Copy to Codex') })
    )

    expect(await screen.findByRole('status')).toHaveTextContent(
      language.t('Copied. Open Codex, paste the prompt and send it.')
    )
    expect(writeText).toHaveBeenLastCalledWith(expectedPrompt)
  })

  it('offers the Skill package and Windows Codex tutorial without a CLI download link', () => {
    renderHoseUsePage()

    expect(
      screen.getByRole('link', { name: language.t('Download Skill') })
    ).toHaveAttribute(
      'href',
      'https://hqdtc.oss-us-west-1.aliyuncs.com/hth-skills/hose-use/skill/hose-use.zip'
    )
    expect(
      screen.queryByRole('link', { name: language.t('Download CLI') })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: language.t('View usage examples') })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: language.t('Codex setup · Windows') })
    ).toHaveAttribute('href', '/docs/tutorials/codex-desktop/windows')
  })

  it('stretches the preparation and installation cards to matching heights in their desktop row', () => {
    renderHoseUsePage()
    const preparation = screen.getByRole('region', {
      name: language.t('Before installation'),
    })
    const installation = screen.getByRole('complementary', {
      name: language.t('Install hose-use'),
    })

    expect(preparation.parentElement).toBe(installation.parentElement)
    expect(preparation.parentElement).toHaveClass('grid', 'items-stretch')
  })

  it('copies a personal approval example that can be sent directly to Codex', async () => {
    const user = userEvent.setup()
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    renderHoseUsePage()
    const examples = screen.getByRole('region', {
      name: language.t('Try an example'),
    })
    expect(
      within(examples)
        .getAllByRole('heading', { level: 3 })
        .map((heading) => heading.textContent)
    ).toEqual([
      language.t('My pending approvals'),
      language.t('My submitted expenses'),
    ])

    await user.click(
      screen.getByRole('button', {
        name: language.t('Copy {{title}} example', {
          title: language.t('My pending approvals'),
        }),
      })
    )

    expect(writeText).toHaveBeenLastCalledWith(
      language.t(
        'Use $hose-use to list the expense reports awaiting my approval, with the report number, amount and current status.'
      )
    )
    expect(
      screen.getByRole('button', { name: language.t('Copied') })
    ).toBeVisible()
  })

  it('keeps the full installation prompt selectable when both clipboard methods fail', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(
      new Error('Clipboard unavailable')
    )
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      value: vi.fn().mockReturnValue(false),
    })
    vi.spyOn(console, 'warn').mockImplementation(() => undefined)
    renderHoseUsePage()

    await user.click(
      screen.getByRole('button', { name: language.t('Copy to Codex') })
    )

    expect(await screen.findByRole('alert')).toHaveTextContent(
      language.t(
        'Copy failed. Select the complete prompt and copy it to Codex manually.'
      )
    )
    const prompt = screen.getByRole('region', {
      name: language.t('Installation prompt'),
    })
    expect(prompt).toHaveAttribute('tabindex', '0')
    prompt.focus()
    expect(prompt).toHaveFocus()
    expect(prompt).toHaveTextContent('hose-use.zip')
  })

  it('updates both the visible guide and copied installation prompt after switching to Chinese', async () => {
    const user = userEvent.setup()
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    renderHoseUsePage()
    const englishPrompt = screen.getByRole('region', {
      name: language.t('Installation prompt'),
    }).textContent
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      'handle Hose document search, submission and approvals.'
    )

    await act(async () => {
      await language.changeLanguage('zh')
    })

    expect(screen.getByText('合思费控 Skill')).toBeVisible()
    const translatedPrompt = screen.getByRole('region', {
      name: language.t('Installation prompt'),
    }).textContent
    expect(translatedPrompt).not.toBe(englishPrompt)
    await user.click(
      screen.getByRole('button', { name: language.t('Copy to Codex') })
    )
    expect(await screen.findByRole('status')).toBeVisible()
    expect(writeText).toHaveBeenLastCalledWith(translatedPrompt)
  })
})
