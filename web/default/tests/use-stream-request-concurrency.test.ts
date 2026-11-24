import { beforeEach, describe, expect, mock, test } from 'bun:test'
import React from 'react'
import { renderToString } from 'react-dom/server'

// Playground 发送流程在首个 chunk 到达前 isGenerating 仍为 false，用户可以在
// 这个窗口内再次发送。若新请求不关闭旧流，旧流被覆盖后既不能被 Stop，也不会
// 在卸载时关闭：两条上游流同时把内容写进同一条 assistant 消息，并各自计费。
class FakeSSE {
  static instances: FakeSSE[] = []
  closed = false
  listeners = new Map<string, Array<(event: unknown) => void>>()
  readyState = 0
  status = 200

  constructor(
    public url: string,
    public options: unknown
  ) {
    FakeSSE.instances.push(this)
  }

  addEventListener(type: string, listener: (event: unknown) => void) {
    const list = this.listeners.get(type) ?? []
    list.push(listener)
    this.listeners.set(type, list)
  }

  stream() {}

  close() {
    this.closed = true
    this.readyState = 2
  }
}

mock.module('sse.js', () => ({ SSE: FakeSSE }))

const { useStreamRequest } = await import(
  '../src/features/playground/hooks/use-stream-request'
)

type StreamRequestApi = ReturnType<typeof useStreamRequest>

function captureStreamRequestApi(): StreamRequestApi {
  let captured: StreamRequestApi | null = null
  function Probe() {
    captured = useStreamRequest()
    return null
  }
  renderToString(React.createElement(Probe))
  if (!captured) throw new Error('hook api was not captured')
  return captured
}

describe('useStreamRequest', () => {
  beforeEach(() => {
    FakeSSE.instances = []
  })

  test('starting a new stream closes the previous one', () => {
    const api = captureStreamRequestApi()
    const callbacks = {
      onUpdate: () => undefined,
      onComplete: () => undefined,
      onError: () => undefined,
    }

    api.sendStreamRequest({} as never, callbacks.onUpdate, callbacks.onComplete, callbacks.onError)
    expect(FakeSSE.instances).toHaveLength(1)
    const first = FakeSSE.instances[0]

    api.sendStreamRequest({} as never, callbacks.onUpdate, callbacks.onComplete, callbacks.onError)
    expect(FakeSSE.instances).toHaveLength(2)
    expect(first.closed).toBe(true)
  })

  test('stopStream closes the active stream', () => {
    const api = captureStreamRequestApi()
    api.sendStreamRequest({} as never, () => undefined, () => undefined, () => undefined)
    const source = FakeSSE.instances[0]

    api.stopStream()
    expect(source.closed).toBe(true)
  })
})
