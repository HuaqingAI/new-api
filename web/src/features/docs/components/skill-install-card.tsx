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
import { Download, Sparkles } from 'lucide-react'
import { useState } from 'react'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'

export type SkillInstallCardContent = {
  label: string
  title: string
  description: string
  copyLabel: string
  copiedLabel: string
  downloadLabel: string
  copyHint: string
  copySuccess: string
  copyError: string
  promptPreviewLabel: string
  promptLabel: string
  unavailableLabel: string
}

type SkillInstallCardProps = {
  prompt: string
  downloadUrl: string
  available: boolean
  idPrefix: string
  content: SkillInstallCardContent
}

export function SkillInstallCard(props: SkillInstallCardProps) {
  const [copyStatus, setCopyStatus] = useState<'success' | 'error' | null>(null)

  return (
    <aside
      aria-label={props.content.label}
      className='bg-muted/50 min-w-0 rounded-xl border p-5 shadow-sm md:p-7 lg:order-2'
    >
      <div className='bg-background text-primary mb-6 hidden size-10 items-center justify-center rounded-lg border md:flex'>
        <Sparkles className='size-5' aria-hidden='true' />
      </div>
      <h2 className='text-2xl font-bold tracking-tight'>
        {props.content.title}
      </h2>
      <p className='text-muted-foreground mt-3 text-sm leading-6'>
        {props.content.description}
      </p>

      {props.available ? (
        <>
          <div className='mt-5 flex flex-col gap-3 sm:flex-row'>
            <CopyButton
              value={props.prompt}
              tooltip={props.content.copyLabel}
              successTooltip={props.content.copiedLabel}
              aria-label={props.content.copyLabel}
              onCopy={() => setCopyStatus('success')}
              onCopyError={() => setCopyStatus('error')}
              variant='default'
              size='lg'
              className='h-11 flex-1 rounded-lg'
            >
              {props.content.copyLabel}
            </CopyButton>
            <Button
              role='link'
              variant='outline'
              size='lg'
              className='bg-background h-11 flex-1 rounded-lg'
              render={
                <a
                  href={props.downloadUrl}
                  target='_blank'
                  rel='noopener noreferrer'
                />
              }
            >
              <Download aria-hidden='true' data-icon='inline-start' />
              {props.content.downloadLabel}
            </Button>
          </div>
          <p className='text-muted-foreground mt-3 text-xs leading-5'>
            {props.content.copyHint}
          </p>
          {copyStatus === 'success' && (
            <p className='text-primary mt-2 text-sm leading-6' role='status'>
              {props.content.copySuccess}
            </p>
          )}
          {copyStatus === 'error' && (
            <p className='text-destructive mt-2 text-sm leading-6' role='alert'>
              {props.content.copyError}
            </p>
          )}
          <div className='bg-background mt-5 min-w-0 rounded-lg border p-4'>
            <p
              id={`${props.idPrefix}-prompt-label`}
              className='text-muted-foreground text-xs font-medium'
            >
              {props.content.promptPreviewLabel}
            </p>
            <pre
              role='region'
              aria-label={props.content.promptLabel}
              aria-describedby={`${props.idPrefix}-prompt-label`}
              tabIndex={0}
              className='hover-scrollbar focus-visible:ring-ring mt-3 max-h-40 overflow-auto rounded-sm font-sans text-xs leading-6 break-words whitespace-pre-wrap outline-none focus-visible:ring-2 md:max-h-72 md:text-[13px]'
            >
              {props.prompt}
            </pre>
          </div>
        </>
      ) : (
        <p className='text-destructive mt-5 text-sm' role='alert'>
          {props.content.unavailableLabel}
        </p>
      )}
    </aside>
  )
}
