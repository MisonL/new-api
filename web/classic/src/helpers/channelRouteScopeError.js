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

// The route Scope panel retries its own requests, so an operator-facing
// message must name the actionable state instead of leaking the axios text
// ("timeout of 30000ms exceeded") into a Toast or Banner.
export function scopeRequestErrorMessage(
  error,
  translate,
  fallbackKey = '路由 Scope 加载失败',
) {
  const serverMessage = error?.response?.data?.message;
  if (typeof serverMessage === 'string' && serverMessage.trim()) {
    return serverMessage;
  }
  const message = String(error?.message || '');
  if (error?.code === 'ECONNABORTED' || /timeout/i.test(message)) {
    return translate('路由数据加载超时，请点击重试');
  }
  if (!error?.response) {
    return translate('路由数据加载失败，请检查网络后重试');
  }
  return translate(fallbackKey);
}
