(component
  (core module $guest
    (memory (export "memory") 4)
    (global $next (mut i32) (i32.const 64))
    (global $posts (mut i32) (i32.const 0))
    (data (i32.const 16) "Hello, ")
    (func $alloc (export "realloc") (param i32 i32 i32 i32) (result i32)
      (local $p i32)
      global.get $next local.get 2 i32.const 1 i32.sub i32.add
      i32.const 0 local.get 2 i32.sub i32.and local.tee $p
      local.get 3 i32.add global.set $next
      local.get 0 if
        local.get $p local.get 0
        local.get 1 local.get 3
        local.get 1 local.get 3 i32.lt_u select
        memory.copy
      end
      local.get $p)
    (func (export "greet") (param $ptr i32) (param $len i32) (result i32)
      (local $dest i32)
      i32.const 0 i32.const 0 i32.const 1 local.get $len i32.const 7 i32.add
      call $alloc local.set $dest
      local.get $dest i32.const 16 i32.const 7 memory.copy
      local.get $dest i32.const 7 i32.add local.get $ptr local.get $len memory.copy
      i32.const 0 local.get $dest i32.store
      i32.const 4 local.get $len i32.const 7 i32.add i32.store
      i32.const 0)
    (func (export "post") (param i32)
      global.get $posts i32.const 1 i32.add global.set $posts
      i32.const 64 global.set $next)
    (func (export "posts") (result i32) global.get $posts)
    (func (export "utf16") (param i32 i32) (result i32)
      i32.const 0 local.get 0 i32.store
      i32.const 4 local.get 1 i32.store
      i32.const 0)
    (func (export "bad-utf8") (result i32)
      i32.const 32 i32.const 255 i32.store8
      i32.const 0 i32.const 32 i32.store
      i32.const 4 i32.const 1 i32.store
      i32.const 0)
    (func (export "bad-realloc") (param i32 i32 i32 i32) (result i32) i32.const -4)
  )
  (core instance $guest (instantiate $guest))
  (func (export "greet") (param "name" string) (result string)
    (canon lift (core func $guest "greet") (memory (core memory $guest "memory"))
      (realloc (core func $guest "realloc")) (post-return (core func $guest "post"))))
  (func (export "post-count") (result u32) (canon lift (core func $guest "posts")))
  (func (export "echo-utf16") (param "value" string) (result string)
    (canon lift (core func $guest "utf16") string-encoding=utf16 (memory (core memory $guest "memory"))
      (realloc (core func $guest "realloc")) (post-return (core func $guest "post"))))
  (func (export "echo-compact") (param "value" string) (result string)
    (canon lift (core func $guest "utf16") string-encoding=latin1+utf16 (memory (core memory $guest "memory"))
      (realloc (core func $guest "realloc")) (post-return (core func $guest "post"))))
  (func (export "bad-utf8") (result string)
    (canon lift (core func $guest "bad-utf8") (memory (core memory $guest "memory"))))
  (func (export "bad-realloc") (param "name" string) (result string)
    (canon lift (core func $guest "greet") (memory (core memory $guest "memory"))
      (realloc (core func $guest "bad-realloc"))))
)
