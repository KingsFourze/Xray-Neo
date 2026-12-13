package cache

import (
	"container/list"
	"sync"
)

// Lru simple, fast lru cache implementation
type Lru interface {
	Get(key interface{}) (value interface{}, ok bool)
	GetKeyFromValue(value interface{}) (key interface{}, ok bool)
	PeekKeyFromValue(value interface{}) (key interface{}, ok bool) // Peek means check but NOT bring to top
	Put(key, value interface{})
	Len() int
}

type lru struct {
	capacity         int
	doubleLinkedlist *list.List
	keyToElement     map[any]*list.Element
	valueToElement   map[any]*list.Element
	mu               sync.Mutex
}

type lruElement struct {
	key   interface{}
	value interface{}
}

// NewLru initializes a lru cache
func NewLru(cap int) Lru {
	return &lru{
		capacity:         cap,
		doubleLinkedlist: list.New(),
		keyToElement:     make(map[any]*list.Element),
		valueToElement:   make(map[any]*list.Element),
	}
}

func (l *lru) Get(key interface{}) (value interface{}, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if element, ok := l.keyToElement[key]; ok {
		l.doubleLinkedlist.MoveToFront(element)
		return element.Value.(*lruElement).value, true
	}
	return nil, false
}

func (l *lru) GetKeyFromValue(value interface{}) (key interface{}, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if element, ok := l.valueToElement[value]; ok {
		l.doubleLinkedlist.MoveToFront(element)
		return element.Value.(*lruElement).key, true
	}
	return nil, false
}

func (l *lru) PeekKeyFromValue(value interface{}) (key interface{}, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if element, ok := l.valueToElement[value]; ok {
		return element.Value.(*lruElement).key, true
	}
	return nil, false
}

func (l *lru) Put(key, value interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if element, ok := l.keyToElement[key]; ok {
		old := element.Value.(*lruElement)
		delete(l.valueToElement, old.value)
		old.value = value
		l.valueToElement[value] = element
		l.doubleLinkedlist.MoveToFront(element)
		return
	}
	element := l.doubleLinkedlist.PushFront(&lruElement{key, value})
	l.keyToElement[key] = element
	l.valueToElement[value] = element
	if l.doubleLinkedlist.Len() > l.capacity {
		toBeRemove := l.doubleLinkedlist.Back()
		l.doubleLinkedlist.Remove(toBeRemove)
		removed := toBeRemove.Value.(*lruElement)
		delete(l.keyToElement, removed.key)
		delete(l.valueToElement, removed.value)
	}
}

func (l *lru) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.doubleLinkedlist.Len()
}
