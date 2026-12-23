import { Tag, Tooltip } from 'antd';
import { useTranslation } from 'react-i18next';

import type { TsubasaStatus } from '@/generated/types';
import { SizeFormatter } from '@/utils';

export default function TsubasaStatusTag({ status }: { status: TsubasaStatus }) {
  const { t } = useTranslation();
  const { state, sessions, up, down } = status;
  const running = state === 'running';
  const label =
    state === 'running'
      ? t('pages.index.xrayStatusRunning')
      : state === 'stopped'
        ? t('pages.index.xrayStatusStop')
        : state === 'error'
          ? t('pages.index.xrayStatusError')
          : state;
  return (
    <Tooltip
      title={
        running
          ? `${t('online')}: ${sessions} · ↑ ${SizeFormatter.sizeFormat(up)} · ↓ ${SizeFormatter.sizeFormat(down)}`
          : 'x-ui-tsubasa.service'
      }
    >
      <Tag color={running ? 'green' : state === 'error' ? 'red' : 'default'}>{label}</Tag>
    </Tooltip>
  );
}
