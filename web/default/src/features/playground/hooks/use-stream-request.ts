import { useCallback, useEffect, useRef, useState } from 'react'
import { SSE } from 'sse.js'
import { getCommonHeaders } from '@/lib/api'
import { API_ENDPOINTS, ERROR_MESSAGES } from '../constants'
import type { ChatCompletionRequest, ChatCompletionChunk } from '../types'

/**
 * Hook for handling streaming chat completion requests
 */
export function useStreamRequest() {
  const sseSourceRef = useRef<SSE | null>(null)
  const isStreamCompleteRef = useRef(false)
  // 发送后首个 chunk 之前 ref 的赋值不会触发渲染，禁用态要等下一个状态更新
  // 才生效；用 state 让「生成中」立即反映到按钮上。
  const [isStreaming, setIsStreaming] = useState(false)

  const sendStreamRequest = useCallback(
    (
      payload: ChatCompletionRequest,
      onUpdate: (type: 'reasoning' | 'content', chunk: string) => void,
      onComplete: () => void,
      onError: (error: string, errorCode?: string) => void,
      onRawEvent?: (data: string) => void
    ) => {
      // 新请求必须关掉在途流：旧引用被覆盖后既不能被 Stop，也不会在卸载时
      // 关闭，两条上游流会同时往同一条 assistant 消息写内容并各自计费。
      if (sseSourceRef.current) {
        sseSourceRef.current.close()
      }
      const source = new SSE(API_ENDPOINTS.CHAT_COMPLETIONS, {
        headers: getCommonHeaders(),
        method: 'POST',
        payload: JSON.stringify(payload),
      })

      sseSourceRef.current = source
      setIsStreaming(true)
      isStreamCompleteRef.current = false

      const closeSource = () => {
        source.close()
        if (sseSourceRef.current === source) {
          sseSourceRef.current = null
          setIsStreaming(false)
        }
      }

      const handleError = (errorMessage: string, errorCode?: string) => {
        if (!isStreamCompleteRef.current) {
          onError(errorMessage, errorCode)
          closeSource()
        }
      }

      source.addEventListener('message', (e: MessageEvent) => {
        // The debug panel's SSE tab shows the frames as they arrived; the
        // caller gates this callback on the panel being open.
        if (typeof e.data === 'string') {
          onRawEvent?.(e.data)
        }
        if (e.data === '[DONE]') {
          isStreamCompleteRef.current = true
          closeSource()
          onComplete()
          return
        }

        try {
          const chunk: ChatCompletionChunk = JSON.parse(e.data)
          const delta = chunk.choices?.[0]?.delta

          if (delta) {
            if (delta.reasoning_content) {
              onUpdate('reasoning', delta.reasoning_content)
            }
            if (delta.content) {
              onUpdate('content', delta.content)
            }
          }
        } catch (error) {
          // eslint-disable-next-line no-console
          console.error('Failed to parse SSE message:', error)
          handleError(ERROR_MESSAGES.PARSE_ERROR)
        }
      })

      source.addEventListener('error', (e: Event & { data?: string }) => {
        // Only handle errors if stream didn't complete normally
        if (source.readyState !== 2) {
          // eslint-disable-next-line no-console
          console.error('SSE Error:', e)
          let errorMessage = e.data || ERROR_MESSAGES.API_REQUEST_ERROR
          let errorCode: string | undefined
          if (e.data) {
            try {
              const parsed = JSON.parse(e.data) as {
                error?: { message?: string; code?: string }
              }
              if (parsed?.error) {
                errorMessage = parsed.error.message || errorMessage
                errorCode = parsed.error.code || undefined
              }
            } catch {
              // not JSON, use raw string
            }
          }
          handleError(errorMessage, errorCode)
        }
      })

      source.addEventListener(
        'readystatechange',
        (e: Event & { readyState?: number }) => {
          const status = (source as unknown as { status?: number }).status
          if (
            e.readyState !== undefined &&
            e.readyState >= 2 &&
            status !== undefined &&
            status !== 200
          ) {
            handleError(`HTTP ${status}: ${ERROR_MESSAGES.CONNECTION_CLOSED}`)
          }
        }
      )

      try {
        source.stream()
      } catch (error: unknown) {
        // eslint-disable-next-line no-console
        console.error('Failed to start SSE stream:', error)
        onError(ERROR_MESSAGES.STREAM_START_ERROR)
        if (sseSourceRef.current === source) {
          sseSourceRef.current = null
          setIsStreaming(false)
        }
      }
    },
    []
  )

  const stopStream = useCallback(() => {
    if (sseSourceRef.current) {
      sseSourceRef.current.close()
      sseSourceRef.current = null
    }
    setIsStreaming(false)
  }, [])

  // 卸载时（路由切走、组件销毁）必须关掉在途 SSE：连接会一直挂着，
  // message 回调继续往已卸载组件里写 onUpdate，并占着一条上游流式会话。
  useEffect(() => {
    return () => {
      const source = sseSourceRef.current
      if (source) {
        source.close()
        sseSourceRef.current = null
      }
    }
  }, [])

  return {
    sendStreamRequest,
    stopStream,
    isStreaming,
  }
}
