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
import { ArrowLeft, ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { DocsTopBar } from './components/docs-top-bar'

export function SkillMarketplacePage() {
  const { t } = useTranslation()

  return (
    <div className='bg-background text-foreground min-h-svh overflow-x-clip'>
      <DocsTopBar />
      <main className='mx-auto max-w-6xl px-4 py-10 md:px-8 md:py-14'>
        <Button
          role='link'
          variant='ghost'
          className='mb-4 h-9'
          render={<Link to='/docs' />}
        >
          <ArrowLeft aria-hidden='true' data-icon='inline-start' />
          {t('Back to documentation')}
        </Button>
        <h1 className='text-3xl leading-tight font-bold tracking-tight text-balance md:text-5xl'>
          {t('Skill Marketplace')}
        </h1>

        <section
          aria-labelledby='generate-image-entry'
          className='bg-card mt-8 flex flex-col gap-5 rounded-xl border p-5 md:flex-row md:items-center md:justify-between md:p-6'
        >
          <div>
            <h2 id='generate-image-entry' className='text-xl font-bold'>
              {t('HTH Image Generation Skill')}
            </h2>
            <p className='text-muted-foreground mt-3 text-sm leading-7'>
              {t(
                'Copy a prompt to let Codex download and install generate-image, then start generating and editing images.'
              )}
            </p>
          </div>
          <Button
            role='link'
            variant='outline'
            className='h-11 shrink-0'
            render={<Link to='/docs/generate-image' />}
          >
            {t('View usage guide')}
            <ArrowRight aria-hidden='true' data-icon='inline-end' />
          </Button>
        </section>
        <section
          aria-labelledby='hose-use-entry'
          className='bg-card mt-5 flex flex-col gap-5 rounded-xl border p-5 md:flex-row md:items-center md:justify-between md:p-6'
        >
          <div>
            <h2 id='hose-use-entry' className='text-xl font-bold'>
              {t('Hose Expense Management Skill')}
            </h2>
            <p className='text-muted-foreground mt-3 text-sm leading-7'>
              {t(
                'Copy a prompt to let Codex download and install hose-use for document search, submission and approvals, covering all Hose expense management requests.'
              )}
            </p>
          </div>
          <Button
            role='link'
            variant='outline'
            className='h-11 shrink-0'
            render={<Link to='/docs/hose-use' />}
          >
            {t('View usage guide')}
            <ArrowRight aria-hidden='true' data-icon='inline-end' />
          </Button>
        </section>
      </main>
    </div>
  )
}
