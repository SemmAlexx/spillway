"""Real local MLX generation. Primary fault drills never substitute fake model text."""
import argparse
import asyncio
import json
from pathlib import Path

from checkpoint import verify_checkpoint

import uvicorn
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse, StreamingResponse
from mlx_lm import load, stream_generate
from mlx_lm.sample_utils import make_sampler

MODEL = 'mlx-community/Qwen3-1.7B-4bit'
REVISION = '3b1b1768f8f8cf8351c712464f906e86c2b8269e'


def event(value):
    return 'data: ' + json.dumps(value, ensure_ascii=False) + '\n\n'


def create_adapter(model_path):
    verify_checkpoint(model_path)
    model, tokenizer = load(str(model_path), tokenizer_config={'trust_remote_code': False})
    app = FastAPI(title='Spillway local model adapter', version='1.0.0')
    lock = asyncio.Lock()

    @app.get('/health')
    def health():
        return {'ready': True, 'kind': 'mlx', 'model': MODEL, 'revision': REVISION,
                'boundary': 'One local model, primary/fallback paths on the same process; not independent-provider HA.'}

    @app.post('/v1/chat/completions')
    @app.post('/primary/v1/chat/completions')
    async def completion(request: Request):
        if request.headers.get('content-length') and int(request.headers['content-length']) > 65536:
            return JSONResponse({'error': 'Request too large.'}, 413)
        body = await request.json()
        max_tokens = body.get('max_tokens', 128)
        messages = body.get('messages', [])
        if (type(max_tokens) is not int or not 1 <= max_tokens <= 256 or
                not isinstance(messages, list) or not 1 <= len(messages) <= 16 or
                any(not isinstance(m, dict) or m.get('role') not in ['user', 'assistant', 'system'] or
                    not isinstance(m.get('content'), str) for m in messages) or
                sum(len(m['content'].encode()) for m in messages) > 16384):
            return JSONResponse({'error': 'Invalid bounded text request.'}, 422)
        scenario = request.headers.get('x-spillway-drill', '') if request.url.path.startswith('/primary/') else ''
        if scenario == 'unavailable':
            return JSONResponse({'error': 'Explicit local pre-content HTTP 503 drill.'}, 503)

        async def stream():
            if scenario == 'slow':
                await asyncio.sleep(5)
                if await request.is_disconnected():
                    return
            async with lock:
                if await request.is_disconnected():
                    return
                prompt = tokenizer.apply_chat_template(messages, tokenize=False,
                    add_generation_prompt=True, enable_thinking=False)
                latest = None
                pieces = 0
                try:
                    for result in stream_generate(model, tokenizer, prompt=prompt,
                            max_tokens=max_tokens, sampler=make_sampler(temp=0), prefill_step_size=512):
                        latest = result
                        if await request.is_disconnected():
                            return
                        if result.text:
                            pieces += 1
                            yield event({'choices': [{'index': 0, 'delta': {'content': result.text},
                                                       'finish_reason': None}]})
                            if scenario == 'interrupt' and pieces >= 2:
                                return
                        await asyncio.sleep(0)
                    if latest is None:
                        yield event({'error': {'message': 'No generation result.'}})
                        return
                    yield event({'choices': [{'index': 0, 'delta': {},
                                               'finish_reason': latest.finish_reason or 'stop'}]})
                    if scenario != 'missing_usage':
                        yield event({'choices': [], 'usage': {'prompt_tokens': latest.prompt_tokens,
                            'completion_tokens': latest.generation_tokens,
                            'total_tokens': latest.prompt_tokens + latest.generation_tokens}})
                    yield 'data: [DONE]\n\n'
                except Exception:
                    yield event({'error': {'message': 'Local generation failed; inspect the private adapter process.'}})

        return StreamingResponse(stream(), media_type='text/event-stream')
    return app


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description='Spillway real local MLX adapter')
    parser.add_argument('--model-path', type=Path, required=True)
    parser.add_argument('--port', type=int, default=8911)
    args = parser.parse_args()
    uvicorn.run(create_adapter(args.model_path), host='127.0.0.1', port=args.port,
                log_level='warning', access_log=False)
