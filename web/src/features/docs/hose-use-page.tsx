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
import { Link } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'

import { DocsTopBar } from './components/docs-top-bar'
import { HoseUseUsageGuide } from './components/hose-use-usage-guide'
import { SkillInstallCard } from './components/skill-install-card'
import { buildHoseUseInstallPrompt, HOSE_USE_RELEASE } from './hose-use-content'

export function HoseUseDocsPage() {
  const { t } = useTranslation()
  const prompt = buildHoseUseInstallPrompt(t)
  const steps = [
    {
      title: t('Copy the installation prompt'),
      description: t('Copy the complete instructions to Codex with one click.'),
    },
    {
      title: t('Install the CLI and Skill'),
      description: t(
        'Send the prompt in your local Codex session to download both packages and check the installation.'
      ),
    },
    {
      title: t('Start with DingTalk'),
      description: t(
        'Sign in to the Windows DingTalk desktop app, then send a task. The Skill verifies your company and employee before continuing.'
      ),
    },
  ]

  return (
    <div className='bg-background text-foreground min-h-svh overflow-x-clip'>
      <DocsTopBar />
      <main className='mx-auto max-w-6xl px-4 py-5 md:px-8 md:py-12'>
        <Button
          role='link'
          variant='ghost'
          className='mb-4 h-9'
          render={<Link to='/docs/skills' />}
        >
          <ArrowLeft aria-hidden='true' data-icon='inline-start' />
          {t('Back to Skill Marketplace')}
        </Button>
        <div className='flex flex-wrap items-center gap-2'>
          <Badge variant='secondary' className='text-primary'>
            {t('Hose Expense Management Skill')}
          </Badge>
          <span className='text-muted-foreground text-xs'>
            hose-use v{HOSE_USE_RELEASE.version}
          </span>
        </div>
        <h1 className='mt-4 text-3xl leading-tight font-bold tracking-tight text-balance md:text-5xl'>
          {t('Let Codex help you')}{' '}
          <span className='text-primary'>
            {t('handle Hose document search, submission and approvals.')}
          </span>
        </h1>
        <p className='text-muted-foreground mt-4 max-w-2xl text-sm leading-7 md:text-base'>
          {t(
            'Install hose-use to manage Hose documents and all Hose expense management requests in natural language.'
          )}
        </p>
        <div className='mt-6 grid items-stretch gap-6 lg:grid-cols-[minmax(0,1.55fr)_minmax(22rem,1fr)]'>
          <SkillInstallCard
            key={prompt}
            idPrefix='hose-use'
            prompt={prompt}
            downloadUrl={HOSE_USE_RELEASE.skillDownloadUrl}
            available
            content={{
              label: t('Install hose-use'),
              title: t('Let Codex handle the installation.'),
              description: t(
                'Copy this prompt into Codex on your computer. It will install the hose-use CLI and Skill, then check that both are ready.'
              ),
              copyLabel: t('Copy to Codex'),
              copiedLabel: t('Copied!'),
              downloadLabel: t('Download Skill'),
              copyHint: t(
                'After copying, switch to Codex, paste the prompt and send it.'
              ),
              copySuccess: t(
                'Copied. Open Codex, paste the prompt and send it.'
              ),
              copyError: t(
                'Copy failed. Select the complete prompt and copy it to Codex manually.'
              ),
              promptPreviewLabel: t(
                'Complete installation prompt — scroll to read'
              ),
              promptLabel: t('Installation prompt'),
              unavailableLabel: t('Installation is temporarily unavailable.'),
            }}
          />
          <section
            aria-labelledby='hose-use-prepare'
            className='bg-card min-w-0 rounded-xl border p-5 shadow-sm md:p-6 lg:order-1'
          >
            <h2 id='hose-use-prepare' className='text-xl font-bold'>
              {t('Before installation')}
            </h2>
            <dl className='mt-5 space-y-4 text-sm'>
              <div>
                <dt className='font-semibold'>Windows · Codex</dt>
                <dd className='text-muted-foreground mt-1 leading-6'>
                  {t(
                    'Use a local Codex session that can access files and run commands. This Skill currently supports Windows only.'
                  )}
                </dd>
              </div>
              <div>
                <dt className='font-semibold'>Python 3</dt>
                <dd className='text-muted-foreground mt-1 leading-6'>
                  {t('Python runs the Skill login scripts.')}
                </dd>
              </div>
              <div>
                <dt className='font-semibold'>
                  {t('DingTalk desktop app')}
                </dt>
                <dd className='text-muted-foreground mt-1 leading-6'>
                  {t(
                    'Install and sign in to the Windows DingTalk desktop app.'
                  )}
                </dd>
              </div>
            </dl>
            <Separator className='my-6' />
            <h3 className='font-semibold'>{t('Get started in three steps')}</h3>
            <ol className='mt-4 space-y-4 text-sm'>
              {steps.map((step, index) => (
                <li key={step.title} className='flex gap-3'>
                  <Badge variant='secondary'>{`0${index + 1}`}</Badge>
                  <div>
                    <p className='font-medium'>{step.title}</p>
                    <p className='text-muted-foreground mt-1 leading-6'>
                      {step.description}
                    </p>
                  </div>
                </li>
              ))}
            </ol>
            <Separator className='my-6' />
            <nav
              aria-label={t('Installation resources')}
              className='flex flex-wrap gap-2'
            >
              <Button
                role='link'
                variant='outline'
                size='sm'
                render={
                  <Link
                    to='/docs/tutorials/$toolId/$systemId'
                    params={{ toolId: 'codex-desktop', systemId: 'windows' }}
                  />
                }
              >
                {t('Codex setup · Windows')}
              </Button>
            </nav>
          </section>
        </div>
        <HoseUseUsageGuide />
      </main>
    </div>
  )
}
