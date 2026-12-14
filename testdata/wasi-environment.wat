(component
  (type $environment-interface (instance
    (type $get (func (result (list (tuple string string)))))
    (export "get-environment" (func (type $get)))))
  (import "wasi:cli/environment@0.2.0" (instance $environment (type $environment-interface)))
  (core module $mem
    (memory (export "memory") 1)
    (global $next (mut i32) (i32.const 8))
    (func (export "realloc") (param i32 i32 i32 i32) (result i32)
      (local $p i32)
      global.get $next local.get 2 i32.const 1 i32.sub i32.add
      i32.const 0 local.get 2 i32.sub i32.and local.tee $p
      local.get 3 i32.add global.set $next
      local.get $p)
    (func (export "post") (param i32) i32.const 8 global.set $next))
  (core instance $mem (instantiate $mem))
  (core func $environment (canon lower (func $environment "get-environment")
    (memory (core memory $mem "memory")) (realloc (core func $mem "realloc"))))
  (core module $app
    (import "env" "get-environment" (func $environment (param i32)))
    (func (export "call") (result i32)
      i32.const 0 call $environment
      i32.const 0))
  (core instance $app (instantiate $app
    (with "env" (instance (export "get-environment" (func $environment))))))
  (func (export "environment") (result (list (tuple string string)))
    (canon lift (core func $app "call")
      (memory (core memory $mem "memory")) (post-return (core func $mem "post"))))
)
