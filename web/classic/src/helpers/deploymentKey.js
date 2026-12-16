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

// 部署密钥的随机生成。
//
// 创建 Ollama 部署时生成的 OLLAMA_API_KEY 会写进部署环境变量，是真正对外的
// 凭据，必须来自密码学安全随机源。crypto.getRandomValues 在非安全上下文
// 同样可用，因此这里不保留 Math.random 降级路径：拿不到安全随机源就抛错，
// 而不是静默发一把可预测的密钥。
const HEX_BYTES = Array.from({ length: 256 }, (_, index) =>
  index.toString(16).padStart(2, '0'),
);

export function generateDeploymentKey(prefix = 'ionet-') {
  const cryptoObj = globalThis.crypto;
  if (!cryptoObj || typeof cryptoObj.getRandomValues !== 'function') {
    throw new Error(
      'crypto.getRandomValues is unavailable: no secure random source for the deployment key',
    );
  }
  const bytes = new Uint8Array(24);
  cryptoObj.getRandomValues(bytes);
  let hex = '';
  for (let i = 0; i < bytes.length; i += 1) {
    hex += HEX_BYTES[bytes[i]];
  }
  return `${prefix}${hex}`;
}
