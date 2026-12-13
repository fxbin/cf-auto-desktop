/**
 * [INPUT]: 并发取消信号
 * [OUTPUT]: 通知全部等待者停止工作
 * [POS]: 为扫描和健康检查提供取消机制
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import "context"

// 每个任务共用一个取消上下文。取消会同时中断网络请求与通道等待。
type StopEvent struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func NewStopEvent() *StopEvent {
	ctx, cancel := context.WithCancel(context.Background())
	return &StopEvent{ctx: ctx, cancel: cancel}
}
func (s *StopEvent) Set()               { s.cancel() }
func (s *StopEvent) C() <-chan struct{} { return s.ctx.Done() }
func (s *StopEvent) IsSet() bool        { return s.ctx.Err() != nil }
