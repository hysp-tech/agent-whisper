# Fixed bootstrap for the macOS sandbox. Expose a small computation surface,
# not an interactive Python environment. Never echo tracebacks or local paths.
import ast
import builtins
import os
import resource
import signal
import sys

# Exit normally on the soft limit. Keep a hard stop for native calls that
# can't return to the Python signal handler in time.
signal.signal(signal.SIGXCPU, lambda *_: os._exit(124))
resource.setrlimit(resource.RLIMIT_CPU, (2, 3))
modules = sys.argv[1].split(', ')


def load(name, globals=None, locals=None, fromlist=(), level=0):
    if level or name not in modules or any(item.startswith('_') or item == '*' for item in fromlist or ()):
        raise ImportError('Use only the listed modules and explicit names')
    return builtins.__import__(name, globals, locals, fromlist, level)


names = '''abs all any bin bool bytes chr complex dict divmod enumerate filter
float format frozenset hex int isinstance len list map max min next oct ord pow
print range reversed round set slice sorted str sum tuple type zip iter repr
Exception ArithmeticError IndexError KeyError TypeError ValueError ZeroDivisionError'''
safe = {name: getattr(builtins, name) for name in names.split()}
safe['__import__'] = load
print('ready')
try:
    tree = ast.parse(sys.stdin.read(), '<block>')
    for node in ast.walk(tree):
        if ((isinstance(node, ast.Attribute) and node.attr.startswith('_')) or
                (isinstance(node, ast.Name) and node.id.startswith('__'))):
            raise ValueError('Private attributes and special names are disabled')
    exec(compile(tree, '<block>', 'exec'), {'__builtins__': safe})
except BaseException as exc:
    line = getattr(exc, 'lineno', None)
    tb = exc.__traceback__
    while tb:
        if tb.tb_frame.f_code.co_filename == '<block>':
            line = tb.tb_lineno
        tb = tb.tb_next
    print(f'{type(exc).__name__}' + (f' on line {line}' if line else '') + f': {exc}')
    sys.exit(1)
