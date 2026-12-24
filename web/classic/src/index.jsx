/*
Copyright (C) 2025 QuantumNous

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

import './helpers/browserCompatibility';
// Semi static APIs (Toast, Modal.confirm, Notification) render through an
// internal root; React 19 removed ReactDOM.render and no longer exposes
// createRoot on the react-dom default export, so without this assignment they
// silently render nothing. Must load before any Semi static API is used.
// The package's side-effect-only adapter module gets dropped from the
// production bundle, so the assignment is made here where it cannot be
// tree-shaken away (verified against dist before/after).
import React from 'react';
import ReactDOM, { createRoot } from 'react-dom/client';
import semiGlobal from '@douyinfe/semi-ui/lib/es/_utils/semi-global';

semiGlobal.config.createRoot = createRoot;
import { BrowserRouter } from 'react-router-dom';
import '@douyinfe/semi-ui/dist/css/semi.css';
import { UserProvider } from './context/User';
import 'react-toastify/dist/ReactToastify.css';
import { StatusProvider } from './context/Status';
import { ThemeProvider } from './context/Theme';
import PageLayout from './components/layout/PageLayout';
import { localeReady } from './i18n/i18n';
import './index.css';
import { LocaleProvider } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import zh_CN from '@douyinfe/semi-ui/lib/es/locale/source/zh_CN';
import en_GB from '@douyinfe/semi-ui/lib/es/locale/source/en_GB';

// 欢迎信息（二次开发者未经允许不准将此移除）
// Welcome message (Do not remove this without permission from the original developer)
if (typeof window !== 'undefined') {
  console.log(
    '%cWE LOVE NEWAPI%c Github: https://github.com/QuantumNous/new-api',
    'color: #10b981; font-weight: bold; font-size: 24px;',
    'color: inherit; font-size: 14px;',
  );
}

function SemiLocaleWrapper({ children }) {
  const { i18n } = useTranslation();
  const semiLocale = React.useMemo(
    () => ({ zh: zh_CN, en: en_GB })[i18n.language] || zh_CN,
    [i18n.language],
  );
  return <LocaleProvider locale={semiLocale}>{children}</LocaleProvider>;
}

// initialization

const RootWrapper = import.meta.env.DEV ? React.Fragment : React.StrictMode;

function renderApp() {
  const root = ReactDOM.createRoot(document.getElementById('root'));
  root.render(
    <RootWrapper>
      <StatusProvider>
        <UserProvider>
          <BrowserRouter
            future={{
              v7_startTransition: true,
              v7_relativeSplatPath: true,
            }}
          >
            <ThemeProvider>
              <SemiLocaleWrapper>
                <PageLayout />
              </SemiLocaleWrapper>
            </ThemeProvider>
          </BrowserRouter>
        </UserProvider>
      </StatusProvider>
    </RootWrapper>,
  );
}

// 语言包按需加载：先等当前语言的词条就绪再渲染，避免首屏先闪一下中文。
void localeReady.then(renderApp);
