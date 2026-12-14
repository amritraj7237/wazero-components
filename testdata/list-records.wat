(component
  (type $entry (record (field "number" u64) (field "enabled" bool)))
  (export $entry-type "entry" (type $entry))
  (core module $graph
    (memory (export "memory") 8)
    (func (export "realloc") (param i32 i32 i32 i32) (result i32)
      local.get 0 if
        i32.const 64 local.get 0
        local.get 1 local.get 3
        local.get 1 local.get 3 i32.lt_u select
        memory.copy
      end
      i32.const 64)
    (func (export "echo") (param i32 i32) (result i32)
      i32.const 0 local.get 0 i32.store
      i32.const 4 local.get 1 i32.store
      i32.const 0))
  (core instance $graph (instantiate $graph))
  (func (export "echo") (param "values" (list $entry-type)) (result (list $entry-type))
    (canon lift (core func $graph "echo")
      (memory (core memory $graph "memory")) (realloc (core func $graph "realloc"))))
)
