(component
  (core module $math
    (func (export "add") (param i32 i32) (result i32)
      local.get 0 local.get 1 i32.add)
    (func (export "trap") unreachable)
  )
  (core instance $math (instantiate $math))
  (func (export "add") (param "a" u32) (param "b" u32) (result u32)
    (canon lift (core func $math "add")))
  (func (export "trap") (canon lift (core func $math "trap")))
)
