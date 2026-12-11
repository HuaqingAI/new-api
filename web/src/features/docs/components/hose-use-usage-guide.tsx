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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'

export function HoseUseUsageGuide() {
  const { t } = useTranslation()
  const [failedExample, setFailedExample] = useState<string | null>(null)
  const examples = [
    {
      id: 'approvals',
      title: t('My pending approvals'),
      prompt: t(
        'Use $hose-use to list the expense reports awaiting my approval, with the report number, amount and current status.'
      ),
    },
    {
      id: 'expenses',
      title: t('My submitted expenses'),
      prompt: t(
        'Use $hose-use to find the expense reports I submitted in the last seven days and summarize their amounts and approval progress.'
      ),
    },
  ]

  return (
    <section aria-labelledby='hose-use-examples' className='mt-12 md:mt-16'>
      <h2 id='hose-use-examples' className='text-2xl font-bold'>
        {t('Try an example')}
      </h2>
      <p className='text-muted-foreground mt-3 text-sm leading-7'>
        {t(
          'Copy an example into Codex after installation. Online tasks use your verified DingTalk identity and company permissions; expense queries stay within your personal business scope.'
        )}
      </p>
      <div className='mt-5 grid gap-4 md:grid-cols-2'>
        {examples.map((example) => (
          <article
            key={example.id}
            className='bg-card min-w-0 rounded-xl border p-5'
          >
            <div className='flex flex-wrap items-center justify-between gap-3'>
              <h3 className='font-semibold'>{example.title}</h3>
              <CopyButton
                value={example.prompt}
                tooltip={t('Copy {{title}} example', { title: example.title })}
                successTooltip={t('Copied!')}
                onCopy={() => setFailedExample(null)}
                onCopyError={() => setFailedExample(example.id)}
                variant='outline'
                size='sm'
              >
                {t('Copy example')}
              </CopyButton>
            </div>
            <pre className='mt-4 font-sans text-sm leading-7 break-words whitespace-pre-wrap'>
              {example.prompt}
            </pre>
            {failedExample === example.id && (
              <p className='text-destructive mt-3 text-sm' role='alert'>
                {t(
                  'Copy failed. Select this example and copy it to Codex manually.'
                )}
              </p>
            )}
          </article>
        ))}
      </div>
    </section>
  )
}
