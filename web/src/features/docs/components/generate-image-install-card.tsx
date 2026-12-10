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
import { SkillInstallCard } from './skill-install-card'

type GenerateImageInstallCardProps = {
  prompt: string
  downloadUrl: string
  available: boolean
}

const GENERATE_IMAGE_INSTALL_CONTENT = {
  label: '安装 generate-image',
  title: '把安装交给 Codex。',
  description:
    '复制下面的提示词，粘贴到你电脑上的 Codex。它会下载、安装并检查 Skill。',
  copyLabel: '复制到 Codex',
  copiedLabel: '已复制！',
  downloadLabel: '下载安装包',
  copyHint: '复制后不会自动打开 Codex，请切换到 Codex 粘贴并发送。',
  copySuccess: '已复制。打开 Codex，粘贴后发送即可。',
  copyError: '复制失败。请选中完整提示词，手动复制到 Codex。',
  promptPreviewLabel: '将复制的完整提示词，可滚动查看',
  promptLabel: '安装提示词',
  unavailableLabel: '安装入口暂不可用。',
}

export function GenerateImageInstallCard(props: GenerateImageInstallCardProps) {
  return (
    <SkillInstallCard
      prompt={props.prompt}
      downloadUrl={props.downloadUrl}
      available={props.available}
      idPrefix='generate-image'
      content={GENERATE_IMAGE_INSTALL_CONTENT}
    />
  )
}
